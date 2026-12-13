import { txtToEpub } from './txtParser'

/**
 * 电子书格式管线（非渲染内核）：MIME 归一、格式嗅探、统一"开书前文件整理"。
 *
 * 为什么要有这一层：foliate-js 的 `makeBook` 只按**魔数**识别 EPUB / MOBI /
 * AZW3(KF8) / FB2 / CBZ / PDF，**不认 TXT**；而本项目多条入口（书库导入、
 * 云端下载、直接打开本地文件）会各自拿到原始字节。把所有"把字节整理成能交给
 * foliate-js 的 File"的逻辑收敛到这里，任意入口行为一致：
 *   - TXT → 先就地转标准 EPUB（txtParser），再走 foliate 渲染；
 *   - 其它格式 → 补上正确的 MIME 与扩展名后原样交给 foliate（它按魔数分发）。
 *
 * 这里只做值的转换，不碰任何 DOM / 引擎实例（遵守 engine 的"只传值"铁律）。
 */

/** 常见格式的实际 MIME（foliate 主要靠魔数/扩展名判定，MIME 用于落盘与 Content-Type）。 */
export const BOOK_MIME: Readonly<Record<string, string>> = {
  epub: 'application/epub+zip',
  mobi: 'application/x-mobipocket-ebook',
  azw: 'application/vnd.amazon.ebook',
  azw3: 'application/vnd.amazon.ebook',
  fb2: 'application/x-fictionbook+xml',
  cbz: 'application/vnd.comicbook+zip',
  pdf: 'application/pdf',
  txt: 'text/plain',
}

/** 服务端可直接抽取正文文本、支持整书翻译与人物关系图谱等后台 AI 任务的格式。 */
export const BACKGROUND_AI_FORMATS: ReadonlySet<string> = new Set([
  'epub',
  'txt',
  'mobi',
  'azw3',
  'fb2',
  'html',
  'md',
])

/**
 * 判断某本书的格式是否支持服务端后台 AI 任务（整书翻译、双语对照、人物关系图谱等）。
 *
 * - PDF 因可能包含扫描图片型页面，明确不支持；
 * - CBZ 为纯图片漫画归档，不含正文文本，不支持；
 * - format 为空时视为未指定（不提前拦截，交由服务端裁决）。
 */
export function supportsBackgroundAI(format?: string): boolean {
  const f = (format ?? '').trim().toLowerCase().replace(/^\./, '')
  if (f === '') return true
  return BACKGROUND_AI_FORMATS.has(f)
}

/** 取格式对应 MIME；未知格式返回 octet-stream（绝不返回空，避免 Content-Type 悬挂）。 */
export function bookMime(format: string): string {
  return BOOK_MIME[format.toLowerCase()] ?? 'application/octet-stream'
}

function ascii(bytes: Uint8Array, start: number, end: number): string {
  let out = ''
  for (let i = start; i < end && i < bytes.length; i += 1) {
    out += String.fromCharCode(bytes[i]!)
  }
  return out
}

/**
 * 按文件头嗅探真实格式（扩展名不可信，与调研报告 A.3 的结论一致）。
 *
 * 判定顺序与 foliate-js `makeBook` 保持一致：
 *   - ZIP 魔数 PK\x03\x04 → 容器类（EPUB / CBZ / FBZ 无法仅靠魔数区分，返回 'epub'，
 *     调用方有声明格式时应以声明为准）；
 *   - `%PDF-` → pdf；
 *   - PalmDB 偏移 60 处的 BOOKMOBI → mobi（覆盖 MOBI / AZW / AZW3/KF8）；
 *   - 文本含 FB2 标记 → fb2；
 *   - 其余（含各类编码的普通文本）→ txt 兜底。
 */
export function detectBookFormat(bytes: Uint8Array): string {
  if (
    bytes.byteLength >= 4 &&
    bytes[0] === 0x50 &&
    bytes[1] === 0x4b &&
    bytes[2] === 0x03 &&
    bytes[3] === 0x04
  ) {
    return 'epub'
  }
  if (
    bytes.byteLength >= 5 &&
    bytes[0] === 0x25 &&
    bytes[1] === 0x50 &&
    bytes[2] === 0x44 &&
    bytes[3] === 0x46 &&
    bytes[4] === 0x2d
  ) {
    return 'pdf'
  }
  if (bytes.byteLength >= 68 && ascii(bytes, 60, 68) === 'BOOKMOBI') {
    return 'mobi'
  }
  const head = ascii(bytes, 0, Math.min(1024, bytes.byteLength))
  if (/<\??xml/i.test(head) && /fb2|FictionBook/i.test(head)) {
    return 'fb2'
  }
  return 'txt'
}

export interface PrepareBookInput {
  /** 书名（TXT 转 EPUB 时的标题来源；非 TXT 不使用）。 */
  title: string
  /** 存储格式串（'txt' / 'epub' / …，会先归一化为小写）。 */
  format: string
  /** 原始文件字节。 */
  bytes: Uint8Array
  /** 非 TXT 场景下的兜底文件名（默认 `book.<format>`）。 */
  fallbackName?: string
}

/**
 * 把某本书的原始字节整理成可直接交给 foliate-js 的 File。
 *
 * TXT 在这里统一转 EPUB（对本地书库导入、云端下载、直接打开三路一致），
 * 其余格式只补 MIME 与扩展名。返回的 File 不进入任何响应式系统（闭包变量）。
 */
export function prepareBookFile(input: PrepareBookInput): File {
  const format = (input.format || 'epub').toLowerCase()
  if (format === 'txt') {
    // 文件名里的路径分隔/非法字符会污染生成的 EPUB 标题，先清洗。
    const safeTitle =
      input.title.replace(/[\\/:*?"<>|\r\n]/g, '').trim() || 'book'
    const txtName = safeTitle.toLowerCase().endsWith('.txt') ? safeTitle : `${safeTitle}.txt`
    return txtToEpub(txtName, input.bytes)
  }
  const name = input.fallbackName ?? `book.${format}`
  const copy = input.bytes.slice().buffer as ArrayBuffer
  return new File([copy], name, { type: bookMime(format) })
}
