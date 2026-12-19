/**
 * 脚注 / 尾注识别与安全纯文本提取（基于 foliate-js/footnotes.js 的判定规则）。
 *
 * 为什么不直接复用 foliate-js 内部的第二个 <foliate-view>：
 *   1. 本项目执行 L2 内容安全隔离，不额外创建未受控的 iframe；
 *   2. 直接从 book.sections[index].createDocument() 提取目标元素并清洗为纯文本，
 *      零闪烁、零脚本执行风险、且在老旧 WebView（Chromium 91）下 100% 稳定。
 */

const REF_TYPES = new Set(['biblioref', 'glossref', 'noteref'])
const REF_ROLES = new Set(['doc-biblioref', 'doc-glossref', 'doc-noteref'])
const INLINE_SELECTOR = 'a, span, sup, sub, em, strong, i, b, small, big'

function getEpubTypes(el: Element | null | undefined): Set<string> {
  const raw =
    el?.getAttributeNS?.('http://www.idpf.org/2007/ops', 'type') ??
    el?.getAttribute?.('epub:type') ??
    ''
  return new Set(raw.split(/\s+/).filter(Boolean))
}

function getRoles(el: Element | null | undefined): Set<string> {
  const raw = el?.getAttribute?.('role') ?? ''
  return new Set(raw.split(/\s+/).filter(Boolean))
}

function isSuperscript(el: Element | null | undefined): boolean {
  if (!el) return false
  if (el.tagName.toLowerCase() === 'sup') return true
  const win = el.ownerDocument?.defaultView
  if (!win) return false
  const { verticalAlign } = win.getComputedStyle(el)
  return (
    verticalAlign === 'super' ||
    verticalAlign === 'top' ||
    verticalAlign === 'text-top' ||
    /^\d/.test(verticalAlign)
  )
}

/**
 * 判定一个章节内 `<a>` 链接是否是脚注/尾注引用。
 * 与 foliate-js/footnotes.js 保持一致：显式 epub:type/role 优先，其次上标启发式。
 */
export function isFootnoteLink(a: Element | null | undefined): boolean {
  if (!a) return false
  const types = getEpubTypes(a)
  const roles = getRoles(a)
  for (const r of REF_ROLES) {
    if (roles.has(r)) return true
  }
  for (const t of REF_TYPES) {
    if (types.has(t)) return true
  }
  if (types.has('backlink') || roles.has('doc-backlink')) return false
  if (isSuperscript(a)) return true
  if (a.children.length === 1 && isSuperscript(a.children[0])) return true
  if (isSuperscript(a.parentElement)) return true
  return false
}

/**
 * 从目标文档中按 anchor 元素向上找到包含完整脚注内容的块级节点，返回清洗后的纯文本。
 */
export function extractFootnoteText(doc: Document, target: Element | Range | null | undefined): string {
  if (!target) return ''
  let el: Element | null = null
  if ('startContainer' in target) {
    const node = target.startContainer
    el = node.nodeType === 1 ? (node as Element) : node.parentElement
  } else {
    el = target
  }
  if (!el) return ''

  let block: Element = el
  while (block.matches?.(INLINE_SELECTOR) && block.parentElement) {
    block = block.parentElement
  }
  if (block === doc.body) {
    const sibling = el.nextElementSibling
    if (sibling && !sibling.matches?.(INLINE_SELECTOR)) {
      block = sibling
    }
  }
  // 克隆后移除返回箭头（backlink）等干扰符号
  const clone = block.cloneNode(true) as Element
  for (const back of Array.from(clone.querySelectorAll('a[role="doc-backlink"], a[epub\\:type~="backlink"]'))) {
    back.remove()
  }
  return (clone.textContent ?? '').replace(/\s+/g, ' ').trim()
}

export interface FootnotePreview {
  href: string
  label: string
  text: string
}
