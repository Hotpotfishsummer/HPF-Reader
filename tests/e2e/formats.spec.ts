import { expect, test, type Page } from '@playwright/test'
import { existsSync } from 'node:fs'
import path from 'node:path'
import { pinReaderBar } from './reader-chrome'

/**
 * 多格式打开回归（TXT / PDF）。
 *
 * 目标：验证「本地文件 → 阅读器」在真实构建产物 / 真实浏览器下的端到端行为，
 * 覆盖 foliate-js 与项目自有解析层的真实几何（happy-dom / jsdom 没有布局引擎测不了）。
 *
 * - TXT：项目统一在 reader/format.ts 就地转 EPUB（foliate-js 不认 TXT），
 *   本用例确认转换后能正常进入阅读、正文可见、能翻页。
 * - PDF：走 foliate fixed-layout + pdf.js 渲染（含 public/pdfjs 运行时资产），
 *   本用例确认页面载入、文本层出现、无未捕获异常、按页翻页。
 *
 * 夹具见 tests/fixtures/books/README.md（都可随时重生成）。
 */
const REPO_ROOT = path.resolve(process.cwd(), '../../..')
const TXT_BOOK = path.join(REPO_ROOT, 'tests', 'fixtures', 'books', 'novel-utf8.txt')
const PDF_BOOK = path.join(REPO_ROOT, 'tests', 'fixtures', 'books', 'sample-text.pdf')

// 顶部栏默认收起，翻页按钮在栏上；功能用例一律先把它 pin 住（约定同 reader.spec.ts）。
test.beforeEach(async ({ page }) => {
  await pinReaderBar(page)
})

interface Probe {
  cfi: string
  textLength: number
  textStart: string
}

async function probe(page: Page): Promise<Probe> {
  return page.evaluate(() => {
    const el = document.querySelector('foliate-view') as unknown as {
      lastLocation?: { cfi?: string }
      renderer?: { getContents?: () => Array<{ doc: Document }> }
    } | null
    // PDF 走 fixed-layout 的跨页（spread），可能有两个 frame（一页空白一页有字），
    // 所以正文要跨所有 frame 汇总，而不是只读 [0]。
    const docs = el?.renderer?.getContents?.() ?? []
    const text = docs
      .map((c) => c.doc?.body?.textContent ?? '')
      .join(' ')
      .replace(/\s+/g, ' ')
      .trim()
    return {
      cfi: el?.lastLocation?.cfi ?? '',
      textLength: text.length,
      textStart: text.slice(0, 60),
    }
  })
}

async function waitForEngine(page: Page): Promise<Probe> {
  await expect(page.getByTestId('reader-loading')).toBeHidden({ timeout: 30_000 })
  await page.waitForSelector('foliate-view')
  // 引擎 ready 只表示「分页器挂好了」，正文 / PDF 文本层是异步填充的。
  // 轮询直到拿到 CFI 且至少一个 frame 出现真实文本（对齐 reader.spec 的语义）。
  await page.waitForFunction(
    () => {
      const el = document.querySelector('foliate-view') as unknown as {
        lastLocation?: { cfi?: string }
        renderer?: { getContents?: () => Array<{ doc: Document }> }
      } | null
      if (!el?.lastLocation?.cfi) return false
      const contents = el.renderer?.getContents?.() ?? []
      return contents.some((c) => (c.doc?.body?.textContent ?? '').trim().length > 0)
    },
    undefined,
    { timeout: 30_000 },
  )
  return probe(page)
}

/** 通过「打开本地文件」入口喂给阅读器（不经过任何后端 / 书库）。 */
async function openLocal(page: Page, file: string): Promise<Probe> {
  await page.goto('/#/')
  await page.getByTestId('local-file-input').setInputFiles(file)
  await expect(page).toHaveURL(/#\/reader\//, { timeout: 20_000 })
  return waitForEngine(page)
}

/** 断言翻页后引擎 cfi 前进（引擎稳定输出，不依赖动画；语义同 reader.spec）。 */
async function expectPageTurn(page: Page, previousCfi: string): Promise<void> {
  await page.getByTestId('next-page').click()
  await page.waitForFunction(
    (prev) => {
      const el = document.querySelector('foliate-view') as unknown as { lastLocation?: { cfi?: string } } | null
      return (el?.lastLocation?.cfi ?? '') !== prev
    },
    previousCfi,
    { timeout: 10_000 },
  )
}

test.describe('多格式打开（TXT / PDF）', () => {
  test('TXT 本地文件 → 就地转 EPUB 后能阅读并翻页', async ({ page }) => {
    test.skip(!existsSync(TXT_BOOK), `缺少夹具 ${TXT_BOOK}`)
    const pageErrors: string[] = []
    page.on('pageerror', (error) => pageErrors.push(String(error)))

    const p = await openLocal(page, TXT_BOOK)
    expect(pageErrors, '打开 TXT 过程中不应有未捕获异常').toEqual([])
    expect(p.textLength).toBeGreaterThan(0)
    // TXT 就地转 EPUB 后，开书落在第一节「前言」（第一章之前的序言文字）。
    expect(p.textStart).toContain('前言')
    await expectPageTurn(page, p.cfi)
  })

  test('PDF 本地文件 → pdf.js 渲染出文本层并能按页翻页', async ({ page }) => {
    test.skip(!existsSync(PDF_BOOK), `缺少夹具 ${PDF_BOOK}`)
    const pageErrors: string[] = []
    page.on('pageerror', (error) => pageErrors.push(String(error)))

    const p = await openLocal(page, PDF_BOOK)
    // ★ 关键断言：pdf.js 运行时资产 / import.meta.glob 崩溃类问题都会表现为
    //   页面异常或文本层缺失。没有异常 + 文本层有内容 = PDF 管线打通。
    expect(pageErrors, '打开 PDF 过程中不应有未捕获异常（pdfjs 资产必须命中）').toEqual([])
    expect(p.cfi).not.toBe('')
    expect(p.textLength).toBeGreaterThan(0)
    expect(p.textStart).toContain('Hello PDF')
    await expectPageTurn(page, p.cfi)
  })
})
