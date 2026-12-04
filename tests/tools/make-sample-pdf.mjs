#!/usr/bin/env node
/**
 * 生成一份最小可用、带文本层的 PDF（pdf.js 可正常解析）。
 *
 * 用途：PDF 渲染管线的端到端回归夹具（tests/e2e/formats.spec.ts 会真实打开它）。
 * 故意做 **2 页**，让 E2E 能验证「按页翻页」（fixed-layout 在末页后不会再产生 relocate）：
 * 第 1 页 "Hello PDF from HPF-Reader"，第 2 页 "Second page from HPF-Reader"。
 * 只用标准 14 字体（Helvetica）+ ASCII 文本：不依赖 cmaps / standard_fonts，
 * 把"渲染管线本身"缩到最小可测单元，避免把字体资产卷进夹具。
 *
 * 用法（仓库根）: node tests/tools/make-sample-pdf.mjs
 */
import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const outPath = resolve(here, '../fixtures/books/sample-text.pdf')

/** 每页一行文本（这行既是正文也是断言要找到的文本层内容）。 */
const PAGES = ['Hello PDF from HPF-Reader', 'Second page from HPF-Reader']

const contentFor = (text) => {
  const body = `BT /F1 24 Tf 72 720 Td (${text}) Tj ET`
  return `<< /Length ${Buffer.byteLength(body, 'latin1')} >>\nstream\n${body}\nendstream`
}

const fontObj = '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>'
const pageObj = (id, contentId) =>
  `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents ${contentId} 0 R ` +
  '/Resources << /Font << /F1 5 0 R >> >> >>'

const bodies = [
  { num: 1, body: '<< /Type /Catalog /Pages 2 0 R >>' },
  { num: 2, body: `<< /Type /Pages /Kids [3 0 R 6 0 R] /Count ${PAGES.length} >>` },
  { num: 3, body: pageObj(3, 4) },
  { num: 4, body: contentFor(PAGES[0]) },
  { num: 5, body: fontObj },
  { num: 6, body: pageObj(6, 7) },
  { num: 7, body: contentFor(PAGES[1]) },
]

const chunks = ['%PDF-1.4\n%\xe2\xe3\xcf\xd3\n']
const offsets = new Map()
for (const { num, body } of bodies) {
  offsets.set(num, Buffer.byteLength(chunks.join(''), 'latin1'))
  chunks.push(`${num} 0 obj\n${body}\nendobj\n`)
}

const xrefStart = Buffer.byteLength(chunks.join(''), 'latin1')
let xref = `xref\n0 ${bodies.length + 1}\n`
xref += '0000000000 65535 f \n'
for (const { num } of bodies) {
  xref += `${String(offsets.get(num)).padStart(10, '0')} 00000 n \n`
}
xref += `trailer\n<< /Size ${bodies.length + 1} /Root 1 0 R >>\nstartxref\n${xrefStart}\n%%EOF\n`
chunks.push(xref)

mkdirSync(dirname(outPath), { recursive: true })
writeFileSync(outPath, Buffer.from(chunks.join(''), 'latin1'))
console.log(`written ${outPath} (${Buffer.byteLength(chunks.join(''), 'latin1')} bytes)`)
