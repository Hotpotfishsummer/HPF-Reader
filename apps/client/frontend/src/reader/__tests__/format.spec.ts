import { describe, expect, it } from 'vitest'
import { bookMime, detectBookFormat, prepareBookFile, supportsBackgroundAI } from '../format'

function bytesOf(...values: number[]): Uint8Array {
  return new Uint8Array(values)
}

describe('bookMime', () => {
  it('覆盖常用格式', () => {
    expect(bookMime('epub')).toBe('application/epub+zip')
    expect(bookMime('pdf')).toBe('application/pdf')
    expect(bookMime('mobi')).toBe('application/x-mobipocket-ebook')
    expect(bookMime('cbz')).toBe('application/vnd.comicbook+zip')
    expect(bookMime('txt')).toBe('text/plain')
  })

  it('未知格式回退 octet-stream，绝不返回空', () => {
    expect(bookMime('docx')).toBe('application/octet-stream')
    expect(bookMime('')).toBe('application/octet-stream')
    expect(bookMime('EPUB')).toBe('application/epub+zip') // 大小写不敏感
  })
})

describe('detectBookFormat（按魔数嗅探，扩展名不可信）', () => {
  it('ZIP 魔数 → epub（容器类兜底）', () => {
    expect(detectBookFormat(bytesOf(0x50, 0x4b, 0x03, 0x04))).toBe('epub')
  })

  it('PDF 魔数 → pdf', () => {
    expect(detectBookFormat(new TextEncoder().encode('%PDF-1.7\n...'))).toBe('pdf')
  })

  it('PalmDB BOOKMOBI（偏移 60）→ mobi', () => {
    const buf = new Uint8Array(128)
    buf.set(new TextEncoder().encode('BOOKMOBI'), 60)
    expect(detectBookFormat(buf)).toBe('mobi')
  })

  it('FB2 标记 → fb2', () => {
    const fb2 = '<?xml version="1.0"?>\n<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">'
    expect(detectBookFormat(new TextEncoder().encode(fb2))).toBe('fb2')
  })

  it('普通文本 → txt（兜底）', () => {
    expect(detectBookFormat(new TextEncoder().encode('第一章 出发\n正文……'))).toBe('txt')
  })
})

describe('prepareBookFile（统一开书前的文件整理）', () => {
  it('TXT 就地转成标准 EPUB', async () => {
    const raw = new TextEncoder().encode('第一章 出发\n这是第一章正文。\n\n第二章 归途\n第二部内容。')
    const file = prepareBookFile({ title: '我的小说', format: 'txt', bytes: raw })
    expect(file).toBeInstanceOf(File)
    expect(file.name).toBe('我的小说.epub')
    expect(file.type).toBe('application/epub+zip')
    // 必须是合法 ZIP（foliate 靠 ZIP 魔数走 EPUB 分支）。
    const head = new Uint8Array(await file.slice(0, 4).arrayBuffer())
    expect([...head]).toEqual([0x50, 0x4b, 0x03, 0x04])
  })

  it('TXT 标题已带 .txt 时不重复追加后缀', () => {
    const raw = new TextEncoder().encode('第一章 出发\n正文')
    const file = prepareBookFile({ title: '我的小说.txt', format: 'txt', bytes: raw })
    expect(file.name).toBe('我的小说.epub')
  })

  it('非 TXT 保留格式并按格式补 MIME', () => {
    const raw = new TextEncoder().encode('%PDF-1.7\n%fake')
    const file = prepareBookFile({
      title: 'book',
      format: 'pdf',
      bytes: raw,
      fallbackName: 'abc123.pdf',
    })
    expect(file.name).toBe('abc123.pdf')
    expect(file.type).toBe('application/pdf')
  })

  it('未知格式 MIME 回退 octet-stream，不中断开书', () => {
    const file = prepareBookFile({
      title: 'book',
      format: 'docx',
      bytes: new TextEncoder().encode('x'),
      fallbackName: 'book.docx',
    })
    expect(file.name).toBe('book.docx')
    expect(file.type).toBe('application/octet-stream')
  })
})

describe('supportsBackgroundAI（后台 AI 文本抽取格式边界）', () => {
  it('放行所有可直接抽取文本的格式', () => {
    for (const f of ['epub', 'EPUB', 'txt', '.txt', 'mobi', 'azw3', 'fb2', 'html', 'md', '']) {
      expect(supportsBackgroundAI(f)).toBe(true)
    }
  })

  it('拦截可能为图片型的 PDF 与纯图片 CBZ', () => {
    expect(supportsBackgroundAI('pdf')).toBe(false)
    expect(supportsBackgroundAI('PDF')).toBe(false)
    expect(supportsBackgroundAI('cbz')).toBe(false)
  })
})
