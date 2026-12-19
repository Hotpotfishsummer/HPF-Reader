import { ApiError, type ApiClient } from './client'
import { drainSseEvents, getAiAccessToken, isAbortError, translateApiError } from './ai'
import { relayFetch } from './relay'

export interface BookIndexStatus {
  bookId: string
  ready: boolean
  passageCount: number
  supported: boolean
  unsupportedReason?: string | null
  activeJobId?: string | null
}

export interface AskHistoryTurn {
  role: 'user' | 'assistant'
  content: string
}

export interface AskSource {
  n: number
  passageIndex: number
  chapterIndex: number
  chapterTitle: string
  progressStart: number
  progressEnd: number
  snippet: string
}

export interface AskBookRequest {
  question: string
  maxProgress: number
  history?: AskHistoryTurn[]
  lang?: string
  model?: string
}

export interface AskStreamOptions {
  signal?: AbortSignal
  onSources?: (sources: AskSource[]) => void
  onDelta?: (chunk: string) => void
  onDone?: (answer: string, sources: AskSource[]) => void
}

export interface RecapBookRequest {
  maxProgress: number
  lang?: string
  model?: string
}

export interface RecapMeta {
  characters: string[]
  fromProgress: number
  toProgress: number
  chapterCount: number
}

export interface RecapStreamOptions {
  signal?: AbortSignal
  onMeta?: (meta: RecapMeta) => void
  onDelta?: (chunk: string) => void
  onDone?: (recap: string, characters: string[]) => void
}

/**
 * 服务端返回 409 index_required 时抛出：
 * 服务端已经自动入队 `book_index` 任务，前端轮询 `jobId` 完成后重试即可。
 */
export class IndexRequiredError extends Error {
  readonly jobId: string
  readonly status: string

  constructor(jobId: string, status: string, message?: string) {
    super(message || 'book index is being prepared')
    this.name = 'IndexRequiredError'
    this.jobId = jobId
    this.status = status
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

async function parseErrorResponse(res: Response): Promise<Error> {
  let payload: unknown
  try {
    payload = await res.json()
  } catch {
    payload = undefined
  }
  const code = isRecord(payload) && typeof payload.code === 'string' ? payload.code : 'http_error'
  const message =
    isRecord(payload) && typeof payload.message === 'string'
      ? payload.message
      : `${res.status} ${res.statusText}`

  if (res.status === 409 && code === 'index_required' && isRecord(payload) && isRecord(payload.details)) {
    const jobId = typeof payload.details.jobId === 'string' ? payload.details.jobId : ''
    const status = typeof payload.details.status === 'string' ? payload.details.status : 'queued'
    if (jobId) {
      return new IndexRequiredError(jobId, status, message)
    }
  }
  const apiError = new ApiError(res.status, code, message, payload)
  const translated = translateApiError(apiError)
  return translated instanceof Error ? translated : apiError
}

async function openSsePost(
  client: ApiClient,
  path: string,
  body: unknown,
  signal?: AbortSignal,
): Promise<Response> {
  const headers = new Headers({ 'Content-Type': 'application/json' })
  const token = getAiAccessToken()
  if (token) headers.set('Authorization', 'Bearer ' + token)

  let res: Response
  try {
    res = await relayFetch(client.baseUrl + path, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
      signal: signal ?? AbortSignal.timeout(120_000),
    })
  } catch (error) {
    if (isAbortError(error)) throw error
    throw new ApiError(0, 'network_error', error instanceof Error ? error.message : String(error))
  }

  if (!res.ok) {
    throw await parseErrorResponse(res)
  }
  if (!res.body) {
    throw new ApiError(res.status, 'no_stream', 'response has no body stream')
  }
  return res
}

export async function getBookIndexStatus(client: ApiClient, bookId: string): Promise<BookIndexStatus> {
  return client.request<BookIndexStatus>('/v1/books/' + encodeURIComponent(bookId) + '/index')
}

export async function askBookStream(
  client: ApiClient,
  bookId: string,
  req: AskBookRequest,
  options: AskStreamOptions = {},
): Promise<{ answer: string; sources: AskSource[] }> {
  const res = await openSsePost(
    client,
    '/v1/books/' + encodeURIComponent(bookId) + '/ask',
    req,
    options.signal,
  )

  const reader = res.body!.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let acc = ''
  let finalAnswer: string | null = null
  let sources: AskSource[] = []
  let streamErr: { code: string; message: string } | null = null

  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const { events, rest } = drainSseEvents(buffer)
      buffer = rest
      for (const ev of events) {
        if (ev.data === '') continue
        let payload: unknown
        try {
          payload = JSON.parse(ev.data)
        } catch {
          continue
        }
        if (!isRecord(payload)) continue
        if (ev.event === 'sources' && Array.isArray(payload.sources)) {
          sources = payload.sources as AskSource[]
          options.onSources?.(sources)
        } else if (ev.event === 'delta' && typeof payload.text === 'string') {
          acc += payload.text
          options.onDelta?.(payload.text)
        } else if (ev.event === 'done') {
          if (Array.isArray(payload.sources)) sources = payload.sources as AskSource[]
          finalAnswer = typeof payload.answer === 'string' ? payload.answer : acc
          options.onDone?.(finalAnswer, sources)
        } else if (ev.event === 'error') {
          streamErr = {
            code: typeof payload.code === 'string' ? payload.code : 'stream_error',
            message: typeof payload.message === 'string' ? payload.message : 'stream error',
          }
        }
      }
    }
  } finally {
    try {
      reader.releaseLock()
    } catch {
      // ignore
    }
  }

  if (streamErr) {
    throw new ApiError(200, streamErr.code, streamErr.message)
  }
  return { answer: finalAnswer ?? acc, sources }
}

export async function recapBookStream(
  client: ApiClient,
  bookId: string,
  req: RecapBookRequest,
  options: RecapStreamOptions = {},
): Promise<{ recap: string; characters: string[] }> {
  const res = await openSsePost(
    client,
    '/v1/books/' + encodeURIComponent(bookId) + '/recap',
    req,
    options.signal,
  )

  const reader = res.body!.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let acc = ''
  let finalRecap: string | null = null
  let characters: string[] = []
  let streamErr: { code: string; message: string } | null = null

  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const { events, rest } = drainSseEvents(buffer)
      buffer = rest
      for (const ev of events) {
        if (ev.data === '') continue
        let payload: unknown
        try {
          payload = JSON.parse(ev.data)
        } catch {
          continue
        }
        if (!isRecord(payload)) continue
        if (ev.event === 'meta') {
          const meta: RecapMeta = {
            characters: Array.isArray(payload.characters) ? (payload.characters as string[]) : [],
            fromProgress: typeof payload.fromProgress === 'number' ? payload.fromProgress : 0,
            toProgress: typeof payload.toProgress === 'number' ? payload.toProgress : req.maxProgress,
            chapterCount: typeof payload.chapterCount === 'number' ? payload.chapterCount : 0,
          }
          characters = meta.characters
          options.onMeta?.(meta)
        } else if (ev.event === 'delta' && typeof payload.text === 'string') {
          acc += payload.text
          options.onDelta?.(payload.text)
        } else if (ev.event === 'done') {
          if (Array.isArray(payload.characters)) characters = payload.characters as string[]
          finalRecap = typeof payload.recap === 'string' ? payload.recap : acc
          options.onDone?.(finalRecap, characters)
        } else if (ev.event === 'error') {
          streamErr = {
            code: typeof payload.code === 'string' ? payload.code : 'stream_error',
            message: typeof payload.message === 'string' ? payload.message : 'stream error',
          }
        }
      }
    }
  } finally {
    try {
      reader.releaseLock()
    } catch {
      // ignore
    }
  }

  if (streamErr) {
    throw new ApiError(200, streamErr.code, streamErr.message)
  }
  return { recap: finalRecap ?? acc, characters }
}
