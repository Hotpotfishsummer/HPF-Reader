import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { inferReadingState, normalizeStringList, useBookMetaStore } from '../stores/bookMetaStore'
import type { BookRecord } from '@/platform'

const sampleBook: BookRecord = {
  id: 'book-1',
  title: 'Original Title',
  author: 'Original Author',
  format: 'epub',
  contentHash: 'abc123',
  sizeBytes: 1024,
  addedAt: '2026-01-01T00:00:00Z',
}

describe('bookMetaStore', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
  })

  it('infers reading state from progress when explicit state is absent', () => {
    expect(inferReadingState(undefined, 0)).toBe('unread')
    expect(inferReadingState(undefined, 25)).toBe('reading')
    expect(inferReadingState(undefined, 99)).toBe('finished')
    expect(inferReadingState('archived', 50)).toBe('archived')
  })

  it('normalizes tags and collections without duplicates', () => {
    expect(normalizeStringList([' 科幻 ', '', '科幻', '精读'])).toEqual(['科幻', '精读'])
  })

  it('persists metadata edits, tags, collections, and view preferences', () => {
    const store = useBookMetaStore()
    store.updateMeta(sampleBook, {
      customTitle: 'Custom Title',
      customAuthor: 'New Author',
      readingState: 'reading',
      rating: 5,
      tags: ['Sci-Fi', 'Favorite', 'Sci-Fi'],
      collections: ['2026 Reads'],
    })

    expect(store.effectiveTitle(sampleBook)).toBe('Custom Title')
    expect(store.effectiveAuthor(sampleBook)).toBe('New Author')
    expect(store.allTags).toEqual(['Favorite', 'Sci-Fi'])
    expect(store.allCollections).toEqual(['2026 Reads'])

    store.setSortBy('rating')
    store.setViewMode('list')

    // Re-create store to verify localStorage persistence.
    setActivePinia(createPinia())
    const reloaded = useBookMetaStore()
    expect(reloaded.effectiveTitle(sampleBook)).toBe('Custom Title')
    expect(reloaded.sortBy).toBe('rating')
    expect(reloaded.viewMode).toBe('list')
  })
})
