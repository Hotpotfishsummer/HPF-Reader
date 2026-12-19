import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import {
  ApiError,
  askBookStream,
  IndexRequiredError,
  isAbortError,
  type AskHistoryTurn,
  type AskSource,
} from '@/api'
import { formatQuotaMessage, quotaFromError } from '@/features/ai/quota'
import { getAiApi } from '@/features/ai/runtime'
import { getSyncRuntime } from '@/features/sync/runtime'

export type AskStatus = 'idle' | 'indexing' | 'streaming' | 'error' | 'quota'

export interface AskMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  sources?: AskSource[]
  streaming?: boolean
  error?: string
}

interface AiJobDTO {
  id: string
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'paused'
  progress?: number
  error?: string | null
}

/**
 * 轮询 book_index 任务直到完成或失败。
 * book_index 不调用 LLM，通常几百毫秒到几秒完成。
 */
export async function waitForBookIndexJob(
  jobId: string,
  signal: AbortSignal,
  onProgress?: (pct: number) => void,
): Promise<void> {
  const client = getSyncRuntime().client
  for (let i = 0; i < 60; i++) {
    if (signal.aborted) {
      throw new DOMException('Aborted', 'AbortError')
    }
    const cur = await client.request<AiJobDTO>('/v1/ai/jobs/' + encodeURIComponent(jobId))
    onProgress?.(Math.round((cur.progress ?? 0) * 100))
    if (cur.status === 'succeeded') return
    if (cur.status === 'failed' || cur.status === 'canceled' || cur.status === 'paused') {
      throw new Error(cur.error || `Index job ${cur.status}`)
    }
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => {
        signal.removeEventListener('abort', onAbort)
        resolve()
      }, 1000)
      const onAbort = () => {
        clearTimeout(timer)
        reject(new DOMException('Aborted', 'AbortError'))
      }
      signal.addEventListener('abort', onAbort, { once: true })
    })
  }
  throw new Error('Indexing timed out, please retry')
}

export function useBookAsk(
  bookId: () => string,
  currentProgress: () => number,
  lang: () => string,
) {
  const messages = ref<AskMessage[]>([])
  const status = ref<AskStatus>('idle')
  const indexingProgress = ref(0)
  const errorText = ref('')
  const quotaMessage = ref('')
  const authError = ref(false)
  const notFound = ref(false)

  let controller: AbortController | null = null
  let seq = 0

  const isBusy = computed(() => status.value === 'indexing' || status.value === 'streaming')

  function cancel(): void {
    if (controller) {
      controller.abort()
      controller = null
    }
    const last = messages.value[messages.value.length - 1]
    if (last && last.role === 'assistant' && last.streaming) {
      last.streaming = false
    }
    if (status.value === 'indexing' || status.value === 'streaming') {
      status.value = 'idle'
    }
  }

  function clear(): void {
    cancel()
    messages.value = []
    errorText.value = ''
    quotaMessage.value = ''
    authError.value = false
    notFound.value = false
    status.value = 'idle'
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      cancel()
    })
  }

  async function send(rawQuestion: string): Promise<void> {
    const question = rawQuestion.trim()
    const id = bookId()
    if (!question || !id) return

    cancel()
    errorText.value = ''
    quotaMessage.value = ''
    authError.value = false
    notFound.value = false

    const runtime = getSyncRuntime()
    runtime.session.syncFromStorage()
    if (!runtime.session.accessToken) {
      authError.value = true
      return
    }
    // 确保 token getter 已注册到 api/ai.ts。
    getAiApi()

    // 提取历史对话（只取已完成且无错的最近 6 轮）。
    const history: AskHistoryTurn[] = messages.value
      .filter((m) => !m.error && m.content.trim() !== '')
      .slice(-6)
      .map((m) => ({ role: m.role, content: m.content }))

    messages.value.push({
      id: `u-${++seq}`,
      role: 'user',
      content: question,
    })
    const assistantMsg: AskMessage = {
      id: `a-${++seq}`,
      role: 'assistant',
      content: '',
      sources: [],
      streaming: true,
    }
    messages.value.push(assistantMsg)
    const msgRef = messages.value[messages.value.length - 1]!

    const local = new AbortController()
    controller = local

    const progress = Math.max(0, Math.min(1, currentProgress()))

    const runStream = async (): Promise<void> => {
      status.value = 'streaming'
      const result = await askBookStream(
        runtime.client,
        id,
        {
          question,
          maxProgress: progress,
          history,
          lang: lang(),
        },
        {
          signal: local.signal,
          onSources: (sources) => {
            msgRef.sources = sources
          },
          onDelta: (chunk) => {
            msgRef.content += chunk
          },
        },
      )
      if (result.answer !== '') msgRef.content = result.answer
      if (result.sources.length > 0) msgRef.sources = result.sources
    }

    try {
      try {
        await runStream()
      } catch (err) {
        if (err instanceof IndexRequiredError) {
          status.value = 'indexing'
          indexingProgress.value = 0
          await waitForBookIndexJob(err.jobId, local.signal, (p) => {
            indexingProgress.value = p
          })
          await runStream()
        } else {
          throw err
        }
      }
      if (controller === local) {
        msgRef.streaming = false
        status.value = 'idle'
      }
    } catch (err) {
      msgRef.streaming = false
      if (isAbortError(err)) {
        if (controller === local) status.value = 'idle'
        return
      }
      if (controller !== local) return
      if (err instanceof ApiError && err.status === 401) {
        authError.value = true
        status.value = 'idle'
        messages.value.pop()
        return
      }
      if (err instanceof ApiError && err.status === 404) {
        notFound.value = true
        status.value = 'idle'
        messages.value.pop()
        return
      }
      const quota = quotaFromError(err)
      if (quota) {
        status.value = 'quota'
        quotaMessage.value = formatQuotaMessage(quota)
        msgRef.error = quotaMessage.value
        return
      }
      status.value = 'error'
      errorText.value = err instanceof Error ? err.message : String(err)
      msgRef.error = errorText.value
    } finally {
      if (controller === local) controller = null
    }
  }

  return {
    messages,
    status,
    indexingProgress,
    errorText,
    quotaMessage,
    authError,
    notFound,
    isBusy,
    send,
    cancel,
    clear,
  }
}
