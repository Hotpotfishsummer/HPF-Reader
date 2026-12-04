import { describe, expect, it } from 'vitest'
import { decodeTxt, splitChapters, txtToEpub } from '../txtParser'

describe('txtParser', () => {
  it('解码 UTF-8 文本', () => {
    const raw = new TextEncoder().encode('测试 UTF-8 文本')
    expect(decodeTxt(raw)).toBe('测试 UTF-8 文本')
  })

  it('剥掉 UTF-8 BOM 后解码', () => {
    const raw = new Uint8Array([0xef, 0xbb, 0xbf, ...new TextEncoder().encode('第一章 开篇')])
    expect(decodeTxt(raw)).toBe('第一章 开篇')
  })

  it('解码 UTF-16LE + BOM 的文本', () => {
    // "第一章"（U+7B2C U+4E00 U+7AE0）+ FF FE BOM
    const raw = new Uint8Array([0xff, 0xfe, 0x2c, 0x7b, 0x00, 0x4e, 0xe0, 0x7a])
    expect(decodeTxt(raw)).toBe('第一章')
  })

  it('无 BOM 的 GBK/GB18030 文本自动解码', () => {
    // "第一章"（GBK：B5DA D2BB D5C2）
    const raw = new Uint8Array([0xb5, 0xda, 0xd2, 0xbb, 0xd5, 0xc2])
    expect(decodeTxt(raw)).toBe('第一章')
  })

  it('无 BOM 的 Big5 文本自动解码', () => {
    // "第一章"（Big5：B2C4 A440 B3B9）
    const raw = new Uint8Array([0xb2, 0xc4, 0xa4, 0x40, 0xb3, 0xb9])
    expect(decodeTxt(raw)).toBe('第一章')
  })

  it('智能探测并分割章节（包含前言与多章节）', () => {
    const text = `
这是书的前言介绍内容。
在第一章开始前。

第一章 初遇
这里是第一章的正文内容。

第二章 重逢
这里是第二章的正文内容。

Chapter 3 The End
Final chapter content.
`
    const chapters = splitChapters(text)
    expect(chapters.length).toBe(4)
    expect(chapters[0]?.title).toBe('前言')
    expect(chapters[0]?.content).toContain('这是书的前言介绍内容')
    expect(chapters[1]?.title).toBe('第一章 初遇')
    expect(chapters[1]?.content).toContain('这里是第一章的正文内容')
    expect(chapters[2]?.title).toBe('第二章 重逢')
    expect(chapters[3]?.title).toBe('Chapter 3 The End')
  })

  it('无章节标题时按字数分段', () => {
    const longText = '这是一段普通的无章节文字。'.repeat(300)
    const chapters = splitChapters(longText)
    expect(chapters.length).toBeGreaterThan(1)
    expect(chapters[0]?.title).toBe('第 1 节')
  })

  it('将文本成功转为标准 EPUB 3 zip 文件', () => {
    const sampleTxt = `
第一章 启程
这是测试正文段落 1。
这是测试正文段落 2。

第二章 探险
继续探险的正文内容。
`
    const raw = new TextEncoder().encode(sampleTxt)
    const file = txtToEpub('MyBook.txt', raw)
    expect(file).toBeInstanceOf(File)
    expect(file.name).toBe('MyBook.epub')
    expect(file.type).toBe('application/epub+zip')
    expect(file.size).toBeGreaterThan(500)
  })
})
