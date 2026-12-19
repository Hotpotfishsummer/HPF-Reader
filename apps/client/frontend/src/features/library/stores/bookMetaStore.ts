import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import type { BookRecord } from '@/platform'
import { getSyncRuntime } from '@/features/sync/runtime'

export type ReadingState = 'unread' | 'reading' | 'finished' | 'archived'
export type LibrarySortKey = 'recent' | 'progress' | 'addedAt' | 'title' | 'author' | 'rating'
export type LibraryViewMode = 'grid' | 'list'

export interface BookOrgMeta {
  readingState?: ReadingState
  rating?: number
  tags: string[]
  collections: string[]
  customTitle?: string
  customAuthor?: string
  customCoverDataUrl?: string
  lastOpenedAt?: number
}

const META_STORAGE_KEY = 'hpf.library.meta.v1'
const PREFS_STORAGE_KEY = 'hpf.library.prefs.v1'

interface LibraryViewPrefs {
  sortBy: LibrarySortKey
  viewMode: LibraryViewMode
}

function loadMetaMap(): Record<string, BookOrgMeta> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(META_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, BookOrgMeta>
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function saveMetaMap(map: Record<string, BookOrgMeta>): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(META_STORAGE_KEY, JSON.stringify(map))
  } catch {
    // ignore storage quota errors
  }
}

function loadPrefs(): LibraryViewPrefs {
  const def: LibraryViewPrefs = { sortBy: 'recent', viewMode: 'grid' }
  if (typeof localStorage === 'undefined') return def
  try {
    const raw = localStorage.getItem(PREFS_STORAGE_KEY)
    if (!raw) return def
    const parsed = JSON.parse(raw) as Partial<LibraryViewPrefs>
    return {
      sortBy: parsed.sortBy ?? 'recent',
      viewMode: parsed.viewMode === 'list' ? 'list' : 'grid',
    }
  } catch {
    return def
  }
}

function savePrefs(prefs: LibraryViewPrefs): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(PREFS_STORAGE_KEY, JSON.stringify(prefs))
  } catch {
    // ignore
  }
}

export function normalizeStringList(items: string[]): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of items) {
    const v = raw.trim()
    if (!v || seen.has(v)) continue
    seen.add(v)
    out.push(v)
  }
  return out
}

export function inferReadingState(explicit: ReadingState | undefined, progress: number): ReadingState {
  if (explicit) return explicit
  if (progress >= 98) return 'finished'
  if (progress > 0) return 'reading'
  return 'unread'
}

export const useBookMetaStore = defineStore('bookMeta', () => {
  const byBookId = ref<Record<string, BookOrgMeta>>(loadMetaMap())
  const initPrefs = loadPrefs()
  const sortBy = ref<LibrarySortKey>(initPrefs.sortBy)
  const viewMode = ref<LibraryViewMode>(initPrefs.viewMode)

  function getMeta(bookId: string): BookOrgMeta {
    return byBookId.value[bookId] ?? { tags: [], collections: [] }
  }

  function effectiveTitle(book: BookRecord): string {
    return byBookId.value[book.id]?.customTitle?.trim() || book.title
  }

  function effectiveAuthor(book: BookRecord): string {
    return byBookId.value[book.id]?.customAuthor?.trim() || book.author
  }

  function effectiveState(bookId: string, progress: number): ReadingState {
    return inferReadingState(byBookId.value[bookId]?.readingState, progress)
  }

  function setSortBy(next: LibrarySortKey): void {
    sortBy.value = next
    savePrefs({ sortBy: sortBy.value, viewMode: viewMode.value })
  }

  function setViewMode(next: LibraryViewMode): void {
    viewMode.value = next
    savePrefs({ sortBy: sortBy.value, viewMode: viewMode.value })
  }

  function recordOpened(bookId: string, now = Date.now()): void {
    if (!bookId) return
    const prev = getMeta(bookId)
    byBookId.value = {
      ...byBookId.value,
      [bookId]: { ...prev, lastOpenedAt: now },
    }
    saveMetaMap(byBookId.value)
  }

  function updateMeta(
    book: BookRecord,
    patch: Partial<BookOrgMeta>,
    cloudBookId?: string | null,
  ): void {
    const prev = getMeta(book.id)
    const next: BookOrgMeta = {
      ...prev,
      ...patch,
      tags: patch.tags !== undefined ? normalizeStringList(patch.tags) : prev.tags,
      collections:
        patch.collections !== undefined
          ? normalizeStringList(patch.collections)
          : prev.collections,
    }
    byBookId.value = {
      ...byBookId.value,
      [book.id]: next,
    }
    saveMetaMap(byBookId.value)

    // 若已同步到云端且已登录，异步把可云端化的字段写回 PATCH /v1/books/{bookId}。
    if (cloudBookId) {
      const runtime = getSyncRuntime()
      runtime.session.syncFromStorage()
      if (runtime.session.accessToken) {
        const body: Record<string, unknown> = {
          metadata: {
            tags: next.tags,
            collections: next.collections,
          },
        }
        if (next.customTitle?.trim()) body.title = next.customTitle.trim()
        if (next.customAuthor !== undefined) body.author = next.customAuthor.trim()
        if (next.readingState) body.readingState = next.readingState
        if (typeof next.rating === 'number' && next.rating >= 1 && next.rating <= 5) {
          body.rating = next.rating
        }
        void runtime.client
          .request('/v1/books/' + encodeURIComponent(cloudBookId), {
            method: 'PATCH',
            body: JSON.stringify(body),
          })
          .catch(() => {
            // 离线或服务端未就绪时忽略，本地元数据始终权威可用。
          })
      }
    }
  }

  const allTags = computed<string[]>(() => {
    const set = new Set<string>()
    for (const m of Object.values(byBookId.value)) {
      for (const t of m.tags ?? []) set.add(t)
    }
    return [...set].sort((a, b) => a.localeCompare(b))
  })

  const allCollections = computed<string[]>(() => {
    const set = new Set<string>()
    for (const m of Object.values(byBookId.value)) {
      for (const c of m.collections ?? []) set.add(c)
    }
    return [...set].sort((a, b) => a.localeCompare(b))
  })

  return {
    byBookId,
    sortBy,
    viewMode,
    allTags,
    allCollections,
    getMeta,
    effectiveTitle,
    effectiveAuthor,
    effectiveState,
    setSortBy,
    setViewMode,
    recordOpened,
    updateMeta,
  }
})
