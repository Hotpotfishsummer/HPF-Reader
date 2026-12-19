import { describe, expect, it } from 'vitest'
import { extractFootnoteText, isFootnoteLink } from '../footnotes'
import { wrapQuoteLines } from '../quoteCard'
import { cleanDictDefinition } from '../offlineDict'

describe('footnotes 识别与纯文本提取', () => {
  it('识别 epub:type="noteref" 与 role="doc-noteref" 链接', () => {
    const doc = document.implementation.createHTMLDocument('')
    const a1 = doc.createElement('a')
    a1.setAttribute('role', 'doc-noteref')
    expect(isFootnoteLink(a1)).toBe(true)

    const a2 = doc.createElement('a')
    a2.setAttribute('epub:type', 'noteref')
    expect(isFootnoteLink(a2)).toBe(true)
  })

  it('识别 <sup> 包裹的上标注释链接并忽略普通正文链接与 backlink', () => {
    const doc = document.implementation.createHTMLDocument('')
    const sup = doc.createElement('sup')
    const aSup = doc.createElement('a')
    aSup.textContent = '[1]'
    sup.appendChild(aSup)
    expect(isFootnoteLink(aSup)).toBe(true)

    const plain = doc.createElement('a')
    plain.textContent = '下一章'
    expect(isFootnoteLink(plain)).toBe(false)

    const back = doc.createElement('a')
    back.setAttribute('role', 'doc-backlink')
    sup.appendChild(back)
    expect(isFootnoteLink(back)).toBe(false)
  })

  it('提取脚注正文并剔除 backlink 干扰文本', () => {
    const doc = document.implementation.createHTMLDocument('')
    doc.body.innerHTML =
      '<aside id="fn1"><p>这是译者注的内容。<a role="doc-backlink" href="#ref1">↩</a></p></aside>'
    const target = doc.getElementById('fn1')
    expect(extractFootnoteText(doc, target)).toBe('这是译者注的内容。')
  })
})

describe('quoteCard 中英文折行', () => {
  it('按宽度折行并在超出最大行数时加省略号', () => {
    const measure = (s: string) => s.length * 10
    const lines = wrapQuoteLines('Hello world from HPF-Reader testing wrap.', measure, 120, 3)
    expect(lines.length).toBeLessThanOrEqual(3)
    expect(lines.join(' ')).toContain('Hello')
  })

  it('支持中文逐字折行', () => {
    const measure = (s: string) => s.length * 10
    const lines = wrapQuoteLines('天地玄黄宇宙洪荒日月盈昃辰宿列张', measure, 60, 10)
    expect(lines.length).toBeGreaterThanOrEqual(3)
    expect(lines.every((l) => l.length <= 6)).toBe(true)
  })
})

describe('offlineDict 释义文本清洗', () => {
  it('清洗 HTML/实体标签并保留换行结构', () => {
    const raw = '<p><b>hello</b> &amp; world<br/>line 2</p>'
    expect(cleanDictDefinition(raw)).toBe('hello & world\nline 2')
  })
})
