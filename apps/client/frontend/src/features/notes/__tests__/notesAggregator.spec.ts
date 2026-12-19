import { beforeEach, describe, expect, it } from 'vitest'
import {
  collectAllLocalNotes,
  exportNotesToAnkiCsv,
  exportNotesToObsidianMarkdown,
  type AggregatedNote,
} from '../notesAggregator'
import type { BookRecord } from '@/platform/types'

describe('notesAggregator', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('collects annotations across multiple books sorted by createdAt desc', () => {
    const books: BookRecord[] = [
      { id: 'b1', title: '三体', author: '刘慈欣', format: 'epub', contentHash: 'h1', sizeBytes: 100, addedAt: '' },
      { id: 'b2', title: 'Sapiens', author: 'Harari', format: 'epub', contentHash: 'h2', sizeBytes: 100, addedAt: '' },
    ]
    localStorage.setItem(
      'hpf.annotations.v1.b1',
      JSON.stringify([
        {
          id: 'a1',
          bookId: 'b1',
          type: 'highlight',
          text: '给岁月以文明',
          note: '经典金句',
          cfi: 'epubcfi(/6/2)',
          chapterTitle: '第二部',
          progression: 42,
          createdAt: '2026-12-10T10:00:00Z',
        },
      ]),
    )
    localStorage.setItem(
      'hpf.annotations.v1.b2',
      JSON.stringify([
        {
          id: 'a2',
          bookId: 'b2',
          type: 'note',
          text: 'Cognitive Revolution',
          note: 'Key turning point',
          cfi: 'epubcfi(/6/4)',
          createdAt: '2026-12-12T10:00:00Z',
        },
      ]),
    )

    const notes = collectAllLocalNotes(books)
    expect(notes).toHaveLength(2)
    expect(notes[0]?.bookTitle).toBe('Sapiens')
    expect(notes[1]?.bookTitle).toBe('三体')
  })

  it('exports Obsidian markdown with YAML frontmatter and quote blocks', () => {
    const notes: AggregatedNote[] = [
      {
        bookId: 'b1',
        bookTitle: '三体',
        bookAuthor: '刘慈欣',
        annotation: {
          id: 'a1',
          bookId: 'b1',
          type: 'highlight',
          text: '给岁月以文明',
          note: '核心主题',
          cfi: 'epubcfi(/6/2)',
          chapterTitle: '黑暗森林',
          progression: 55,
          createdAt: '2026-12-10T10:00:00Z',
        },
      },
    ]

    const md = exportNotesToObsidianMarkdown(notes, new Date('2026-12-13T00:00:00Z'))
    expect(md).toContain('---')
    expect(md).toContain('author: "刘慈欣"')
    expect(md).toContain('tags:\n  - hpf-reader')
    expect(md).toContain('> 给岁月以文明')
    expect(md).toContain('- **想法**：核心主题')
  })

  it('exports UTF-8 BOM Anki CSV with proper escaping', () => {
    const notes: AggregatedNote[] = [
      {
        bookId: 'b1',
        bookTitle: 'Book "A"',
        bookAuthor: 'Author',
        annotation: {
          id: 'a1',
          bookId: 'b1',
          type: 'highlight',
          text: 'Hello, "world"',
          note: 'Greeting',
          cfi: 'epubcfi(/6/2)',
          chapterTitle: 'Ch 1',
          createdAt: '2026-12-10T10:00:00Z',
        },
      },
    ]

    const csv = exportNotesToAnkiCsv(notes)
    expect(csv.startsWith('\uFEFFFront,Back,Source,Tags')).toBe(true)
    expect(csv).toContain('"Hello, ""world""","Greeting","Book ""A"" · Ch 1","hpf-reader highlight"')
  })
})
