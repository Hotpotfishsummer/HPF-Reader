import type { AnnotationItem } from '@/reader/annotationStore'
import type { BookRecord } from '@/platform/types'

export interface AggregatedNote {
  annotation: AnnotationItem
  bookId: string
  bookTitle: string
  bookAuthor: string
}

const ANNOTATION_PREFIX = 'hpf.annotations.v1.'

/** 扫描本地全部书籍的标注存储，并与书库元数据合并为跨书笔记列表（按创建时间倒序）。 */
export function collectAllLocalNotes(books: readonly BookRecord[]): AggregatedNote[] {
  if (typeof localStorage === 'undefined') return []

  const bookMap = new Map<string, BookRecord>()
  for (const b of books) {
    bookMap.set(b.id, b)
  }

  const out: AggregatedNote[] = []
  for (let i = 0; i < localStorage.length; i++) {
    const key = localStorage.key(i)
    if (!key || !key.startsWith(ANNOTATION_PREFIX)) continue
    const bookId = key.slice(ANNOTATION_PREFIX.length)
    if (!bookId) continue
    try {
      const raw = localStorage.getItem(key)
      if (!raw) continue
      const list = JSON.parse(raw)
      if (!Array.isArray(list)) continue
      const meta = bookMap.get(bookId)
      const bookTitle = meta?.title || bookId
      const bookAuthor = meta?.author || ''
      for (const item of list as AnnotationItem[]) {
        if (!item || typeof item.id !== 'string') continue
        out.push({
          annotation: item,
          bookId,
          bookTitle,
          bookAuthor,
        })
      }
    } catch {
      // 跳过损坏的单条缓存
    }
  }

  out.sort((a, b) => (Date.parse(b.annotation.createdAt) || 0) - (Date.parse(a.annotation.createdAt) || 0))
  return out
}

/** 导出为 Obsidian 友好 Markdown（含 YAML frontmatter、按书与章节分组、原文引用与想法批注）。 */
export function exportNotesToObsidianMarkdown(notes: readonly AggregatedNote[], exportedAt: Date = new Date()): string {
  const byBook = new Map<string, { title: string; author: string; items: AggregatedNote[] }>()
  for (const n of notes) {
    const existing = byBook.get(n.bookId)
    if (existing) {
      existing.items.push(n)
    } else {
      byBook.set(n.bookId, { title: n.bookTitle, author: n.bookAuthor, items: [n] })
    }
  }

  const singleBook = byBook.size === 1 ? Array.from(byBook.values())[0] : null
  const lines: string[] = [
    '---',
    `title: "${escapeYaml(singleBook ? `${singleBook.title} - 阅读笔记` : 'HPF Reader 阅读笔记合集')}"`,
  ]
  if (singleBook?.author) {
    lines.push(`author: "${escapeYaml(singleBook.author)}"`)
  }
  lines.push(
    `exported_at: "${exportedAt.toISOString()}"`,
    `notes_count: ${notes.length}`,
    'tags:',
    '  - hpf-reader',
    '  - reading-notes',
    '---',
    '',
  )

  for (const group of byBook.values()) {
    lines.push(`# ${group.title}`)
    if (group.author) {
      lines.push(`*${group.author}*`, '')
    } else {
      lines.push('')
    }

    for (const entry of group.items) {
      const a = entry.annotation
      const metaBits: string[] = []
      if (a.chapterTitle) metaBits.push(a.chapterTitle)
      if (typeof a.progression === 'number') metaBits.push(`${Math.round(a.progression)}%`)
      if (metaBits.length > 0) {
        lines.push(`### ${metaBits.join(' · ')}`)
      }
      if (a.text) {
        for (const quoteLine of a.text.trim().split('\n')) {
          lines.push(`> ${quoteLine}`)
        }
      }
      if (a.note) {
        lines.push('', `- **想法**：${a.note.trim()}`)
      }
      lines.push('')
    }
  }

  return lines.join('\n').trimEnd() + '\n'
}

/** 导出为 Anki CSV（UTF-8 BOM，列：Front, Back, Source, Tags），可直接导入 Anki 制作复习卡片。 */
export function exportNotesToAnkiCsv(notes: readonly AggregatedNote[]): string {
  const rows: string[] = ['Front,Back,Source,Tags']
  for (const entry of notes) {
    const a = entry.annotation
    const front = (a.text || a.chapterTitle || '').trim()
    const back = (a.note || '').trim() || (a.type === 'bookmark' ? `书签位置 (${Math.round(a.progression ?? 0)}%)` : front)
    if (!front && !back) continue
    const source = [entry.bookTitle, a.chapterTitle].filter(Boolean).join(' · ')
    const tags = ['hpf-reader', a.type].join(' ')
    rows.push([csvCell(front), csvCell(back), csvCell(source), csvCell(tags)].join(','))
  }
  return '\uFEFF' + rows.join('\r\n') + '\r\n'
}

function escapeYaml(s: string): string {
  return s.replace(/\\/g, '\\\\').replace(/"/g, '\\"')
}

function csvCell(value: string): string {
  const escaped = value.replace(/"/g, '""')
  return `"${escaped}"`
}

/** 触发浏览器/桌面 WebView 下载文本文件。 */
export function downloadTextFile(filename: string, content: string, mimeType: string): void {
  const blob = new Blob([content], { type: mimeType })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
