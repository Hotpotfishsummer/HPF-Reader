import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import { ApiError, IndexRequiredError, isAbortError, recapBookStream } from '@/api'
import { formatQuotaMessage, quotaFromError } from '@/features/ai/quota'
import { getAiApi } from '@/features/ai/runtime'
import { getSyncRuntime } from '@/features/sync/runtime'
import { waitForBookIndexJob } from './useBookAsk'

export type RecapStatus = 'idle' | 'indexing' | 'streaming' | 'done' | 'error' | 'quota'

const LAST_READ_PREFIX = 'hpf.recap.lastRead.v1.'
const CACHE_PREFIX = 'hpf.recap.cache.v1.'
const DAY_MS = 86_400_000

/** 默认超过 3 天未读同一本书时自动弹出「前情提要」浮卡。 */
export const DEFAULT_RECAP_IDLE_DAYS = 3

export interface CachedRecap {
  text: string
  characters: string[]
  chapterCount: number
  savedAt: number
}

export function getLastReadTime(bookId: string): number | null {
  if (!bookId || typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(LAST_READ_PREFIX + bookId)
    if (!raw) return null
    const n = Number(raw)
    return Number.isFinite(n) && n > 0 ? n : null
  } catch {
    return null
  }
}

export function recordBookReadTime(bookId: string, now = Date.now()): void {
  if (!bookId || typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(LAST_READ_PREFIX + bookId, String(now))
  } catch {
    // ignore storage quota errors
  }
}

/**
 * 纯函数：判断是否应自动弹出「前情提要」浮卡。
 *
 * 条件：
 *  - thresholdDays > 0（0 表示关闭自动触发）；
 *  - 进度 >= 1%（刚打开的新书不需要提要）；
 *  - 距离上次阅读超过 thresholdDays 天。
 */
export function shouldAutoShowRecap(
  lastReadMs: number | null,
  progress: number,
  thresholdDays = DEFAULT_RECAP_IDLE_DAYS,
  now = Date.now(),
): boolean {
  if (thresholdDays <= 0) return false
  if (!Number.isFinite(progress) || progress < 0.01) return false
  if (lastReadMs === null || !Number.isFinite(lastReadMs) || lastReadMs <= 0) return false
  return now - lastReadMs >= thresholdDays * DAY_MS
}

/**
 * 缓存键：按 0.5% 进度桶（200 档）切分，避免微调翻页或反复开关书重复花钱。
 */
export function recapCacheKey(bookId: string, progress: number, lang: string): string {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(progress) ? progress : 0))
  const bucket = Math.round(clamped * 200)
  return `${CACHE_PREFIX}${bookId}:${bucket}:${lang || 'zh'}`
}

export function readCachedRecap(bookId: string, progress: number, lang: string): CachedRecap | null {
  if (!bookId || typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(recapCacheKey(bookId, progress, lang))
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<CachedRecap>
    if (typeof parsed.text !== 'string' || parsed.text.trim() === '') return null
    return {
      text: parsed.text,
      characters: Array.isArray(parsed.characters) ? parsed.characters : [],
      chapterCount: typeof parsed.chapterCount === 'number' ? parsed.chapterCount : 0,
      savedAt: typeof parsed.savedAt === 'number' ? parsed.savedAt : 0,
    }
  } catch {
    return null
  }
}

export function writeCachedRecap(
  bookId: string,
  progress: number,
  lang: string,
  entry: CachedRecap,
): void {
  if (!bookId || typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(recapCacheKey(bookId, progress, lang), JSON.stringify(entry))
  } catch {
    // ignore storage quota errors
  }
}

export function useRecap(
  bookId: () => string,
  currentProgress: () => number,
  lang: () => string,
) {
  const visible = ref(false)
  const status = ref<RecapStatus>('idle')
  const text = ref('')
  const characters = ref<string[]>([])
  const chapterCount = ref(0)
  const errorText = ref('')
  const quotaMessage = ref('')
  const fromCache = ref(false)
  const indexingProgress = ref(0)

  let controller: AbortController | null = null

  const isBusy = computed(() => status.value === 'indexing' || status.value === 'streaming')

  function cancel(): void {
    if (controller) {
      controller.abort()
      controller = null
    }
    if (status.value === 'indexing' || status.value === 'streaming') {
      status.value = text.value ? 'done' : 'idle'
    }
  }

  function dismiss(): void {
    cancel()
    visible.value = false
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      cancel()
    })
  }

  async function trigger(opts: { force?: boolean } = {}): Promise<void> {
    const id = bookId()
    const progress = Math.max(0, Math.min(1, currentProgress()))
    const curLang = lang()
    if (!id) return

    visible.value = true
    errorText.value = ''
    quotaMessage.value = ''
    fromCache.value = false

    if (!opts.force) {
      const cached = readCachedRecap(id, progress, curLang)
      if (cached) {
        text.value = cached.text
        characters.value = cached.characters
        chapterCount.value = cached.chapterCount
        fromCache.value = true
        status.value = 'done'
        return
      }
    }

    const runtime = getSyncRuntime()
    runtime.session.syncFromStorage()
    if (!runtime.session.accessToken) {
      status.value = 'error'
      errorText.value = 'sign_in_required'
      return
    }
    getAiApi()

    cancel()
    text.value = ''
    characters.value = []
    chapterCount.value = 0

    const local = new AbortController()
    controller = local

    const runStream = async (): Promise<void> => {
      status.value = 'streaming'
      const result = await recapBookStream(
        runtime.client,
        id,
        { maxProgress: progress, lang: curLang },
        {
          signal: local.signal,
          onMeta: (meta) => {
            characters.value = meta.characters
            chapterCount.value = meta.chapterCount
          },
          onDelta: (chunk) => {
            text.value += chunk
          },
        },
      )
      if (result.recap !== '') text.value = result.recap
      if (result.characters.length > 0) characters.value = result.characters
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
        status.value = 'done'
        if (text.value.trim() !== '') {
          writeCachedRecap(id, progress, curLang, {
            text: text.value,
            characters: characters.value,
            chapterCount: chapterCount.value,
            savedAt: Date.now(),
          })
        }
      }
    } catch (err) {
      if (isAbortError(err)) {
        if (controller === local) status.value = text.value ? 'done' : 'idle'
        return
      }
      if (controller !== local) return
      const quota = quotaFromError(err)
      if (quota) {
        status.value = 'quota'
        quotaMessage.value = formatQuotaMessage(quota)
        return
      }
      status.value = 'error'
      if (err instanceof ApiError && err.status === 401) {
        errorText.value = 'sign_in_required'
      } else {
        errorText.value = err instanceof Error ? err.message : String(err)
      }
    } finally {
      if (controller === local) controller = null
    }
  }

  return {
    visible,
    status,
    text,
    characters,
    chapterCount,
    errorText,
    quotaMessage,
    fromCache,
    indexingProgress,
    isBusy,
    trigger,
    cancel,
    dismiss,
  }
}
