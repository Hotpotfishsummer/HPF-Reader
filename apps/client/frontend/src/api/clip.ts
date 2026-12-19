import { ApiError, type ApiClient } from './client'
import { getAiAccessToken } from './ai'
import { relayFetch } from './relay'
import type { BookDto } from './contract'

export interface ClipBookResult {
  book: BookDto
  chapterCount: number
  imageCount: number
  deduplicated: boolean
}

export interface RssFeedItem {
  title: string
  link: string
  author?: string
  publishedAt?: string
  summary?: string
}

export interface RssFeedPreview {
  title: string
  description?: string
  link?: string
  items: RssFeedItem[]
}

async function postClipJson<T>(client: ApiClient, path: string, body: unknown, timeoutMs = 60_000): Promise<T> {
  const headers = new Headers({ 'Content-Type': 'application/json' })
  const token = getAiAccessToken()
  if (token) headers.set('Authorization', 'Bearer ' + token)

  let res: Response
  try {
    res = await relayFetch(client.baseUrl + path, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(timeoutMs),
    })
  } catch (err) {
    throw new ApiError(0, 'network_error', err instanceof Error ? err.message : String(err))
  }

  let payload: unknown
  try {
    payload = await res.json()
  } catch {
    payload = undefined
  }
  if (!res.ok) {
    const rec = typeof payload === 'object' && payload !== null ? (payload as Record<string, unknown>) : null
    const code = typeof rec?.code === 'string' ? rec.code : 'http_error'
    const message = typeof rec?.message === 'string' ? rec.message : `${res.status} ${res.statusText}`
    throw new ApiError(res.status, code, message, payload)
  }
  return payload as T
}

export function clipUrl(
  client: ApiClient,
  input: { url: string; title?: string; author?: string },
): Promise<ClipBookResult> {
  return postClipJson<ClipBookResult>(client, '/v1/clip/url', input, 45_000)
}

export function previewRss(client: ApiClient, url: string): Promise<RssFeedPreview> {
  return postClipJson<RssFeedPreview>(client, '/v1/clip/rss/preview', { url }, 30_000)
}

export function clipRssDigest(
  client: ApiClient,
  input: { feedUrl?: string; urls?: string[]; title?: string; author?: string; maxItems?: number },
): Promise<ClipBookResult> {
  return postClipJson<ClipBookResult>(client, '/v1/clip/rss/digest', input, 75_000)
}
