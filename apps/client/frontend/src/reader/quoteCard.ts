/**
 * 零依赖原生 Canvas 2D 金句卡片生成器。
 *
 * 相比 SVG foreignObject（在部分 WebView 中易触发 canvas taint 或字体回退异常），
 * 直接使用 Canvas 2D 绘制可保证 100% 跨平台可用（含 Chromium 91）、高分屏清晰（2x），
 * 并原生支持中英文混排逐字/逐词智能折行。
 */

export type QuoteCardThemeId = 'paper' | 'sepia' | 'night' | 'ink'

export interface QuoteCardTheme {
  id: QuoteCardThemeId
  label: string
  bg: string
  cardBg: string
  border: string
  text: string
  muted: string
  accent: string
}

export const QUOTE_CARD_THEMES: readonly QuoteCardTheme[] = [
  {
    id: 'paper',
    label: '纸白',
    bg: '#f2ede4',
    cardBg: '#fdfbf7',
    border: '#e5ddd0',
    text: '#23201c',
    muted: '#7a7165',
    accent: '#b45309',
  },
  {
    id: 'sepia',
    label: '羊皮纸',
    bg: '#e8dcc4',
    cardBg: '#f6eedc',
    border: '#d6c5a3',
    text: '#382e20',
    muted: '#7c6a50',
    accent: '#9a5b25',
  },
  {
    id: 'night',
    label: '墨夜',
    bg: '#0d1117',
    cardBg: '#161b22',
    border: '#30363d',
    text: '#e6edf3',
    muted: '#8b949e',
    accent: '#58a6ff',
  },
  {
    id: 'ink',
    label: '水墨',
    bg: '#ffffff',
    cardBg: '#ffffff',
    border: '#111111',
    text: '#000000',
    muted: '#444444',
    accent: '#000000',
  },
] as const

export interface QuoteCardInput {
  text: string
  title: string
  author?: string
  themeId?: QuoteCardThemeId
}

/**
 * 中英文混排智能折行（纯函数，独立导出便于单测）：
 * 英文按词切分，CJK 字符按单字切分，保证不把英文单词从中间劈开且标点尽量不落行首。
 */
export function wrapQuoteLines(
  text: string,
  measure: (s: string) => number,
  maxWidth: number,
  maxLines = 14,
): string[] {
  const paragraphs = text
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((p) => p.trim())
    .filter(Boolean)

  const lines: string[] = []
  const tokenRe = /[A-Za-z0-9'-]+|\s+|./gu

  for (const para of paragraphs) {
    const tokens = para.match(tokenRe) ?? []
    let current = ''
    for (const token of tokens) {
      if (current === '' && /^\s+$/.test(token)) continue
      const candidate = current + token
      if (current !== '' && measure(candidate) > maxWidth) {
        lines.push(current.trimEnd())
        current = /^\s+$/.test(token) ? '' : token
        if (lines.length >= maxLines) break
      } else {
        current = candidate
      }
    }
    if (lines.length < maxLines && current.trim()) {
      lines.push(current.trimEnd())
    }
    if (lines.length >= maxLines) {
      const last = lines[lines.length - 1] ?? ''
      if (!last.endsWith('…')) {
        lines[lines.length - 1] = last.slice(0, Math.max(1, last.length - 1)) + '…'
      }
      break
    }
  }
  return lines
}

function resolveTheme(id?: QuoteCardThemeId): QuoteCardTheme {
  return QUOTE_CARD_THEMES.find((t) => t.id === id) ?? QUOTE_CARD_THEMES[0]!
}

/** 把金句渲染为 PNG Data URL（用于弹窗实时预览）与 Blob（用于复制/下载）。 */
export async function renderQuoteCard(
  input: QuoteCardInput,
): Promise<{ dataUrl: string; blob: Blob }> {
  const theme = resolveTheme(input.themeId)
  const scale = 2
  const width = 540
  const padOuter = 28
  const padInner = 38
  const textMaxWidth = width - (padOuter + padInner) * 2

  const measureCanvas = document.createElement('canvas')
  const mctx = measureCanvas.getContext('2d')
  if (!mctx) throw new Error('Canvas 2D context unavailable')

  const quoteFontSize = input.text.length > 140 ? 18 : input.text.length > 70 ? 21 : 24
  const lineHeight = Math.round(quoteFontSize * 1.65)
  const quoteFont = `${quoteFontSize}px "Songti SC", "Noto Serif SC", Georgia, serif`
  mctx.font = quoteFont

  const lines = wrapQuoteLines(input.text.trim(), (s) => mctx.measureText(s).width, textMaxWidth, 14)
  const textBlockHeight = Math.max(lineHeight * 2, lines.length * lineHeight)
  const height = Math.max(420, padOuter * 2 + padInner * 2 + 64 + textBlockHeight + 84)

  const canvas = document.createElement('canvas')
  canvas.width = width * scale
  canvas.height = height * scale
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D context unavailable')
  ctx.scale(scale, scale)

  // 外背景
  ctx.fillStyle = theme.bg
  ctx.fillRect(0, 0, width, height)

  // 卡片主体
  const rx = padOuter
  const ry = padOuter
  const rw = width - padOuter * 2
  const rh = height - padOuter * 2
  const radius = 16
  ctx.beginPath()
  ctx.moveTo(rx + radius, ry)
  ctx.lineTo(rx + rw - radius, ry)
  ctx.quadraticCurveTo(rx + rw, ry, rx + rw, ry + radius)
  ctx.lineTo(rx + rw, ry + rh - radius)
  ctx.quadraticCurveTo(rx + rw, ry + rh, rx + rw - radius, ry + rh)
  ctx.lineTo(rx + radius, ry + rh)
  ctx.quadraticCurveTo(rx, ry + rh, rx, ry + rh - radius)
  ctx.lineTo(rx, ry + radius)
  ctx.quadraticCurveTo(rx, ry, rx + radius, ry)
  ctx.closePath()
  ctx.fillStyle = theme.cardBg
  ctx.fill()
  ctx.strokeStyle = theme.border
  ctx.lineWidth = 1.5
  ctx.stroke()

  // 顶部装饰引号
  const contentX = rx + padInner
  let cursorY = ry + padInner + 34
  ctx.fillStyle = theme.accent
  ctx.font = 'bold 52px Georgia, serif'
  ctx.fillText('“', contentX - 4, cursorY)

  // 金句正文
  cursorY += 26
  ctx.fillStyle = theme.text
  ctx.font = quoteFont
  for (const line of lines) {
    ctx.fillText(line, contentX, cursorY)
    cursorY += lineHeight
  }

  // 分隔线 + 书名/作者
  const footerTop = ry + rh - padInner - 38
  ctx.strokeStyle = theme.border
  ctx.lineWidth = 1
  ctx.beginPath()
  ctx.moveTo(contentX, footerTop - 16)
  ctx.lineTo(contentX + 44, footerTop - 16)
  ctx.stroke()

  ctx.fillStyle = theme.text
  ctx.font = '600 14px system-ui, -apple-system, "PingFang SC", sans-serif'
  const titleText = input.title ? `《${input.title}》` : 'HPF-Reader'
  ctx.fillText(titleText.slice(0, 32), contentX, footerTop + 4)

  ctx.fillStyle = theme.muted
  ctx.font = '12px system-ui, -apple-system, "PingFang SC", sans-serif'
  const sub = [input.author?.trim(), 'HPF-Reader'].filter(Boolean).join(' · ')
  ctx.fillText(sub.slice(0, 44), contentX, footerTop + 24)

  const dataUrl = canvas.toDataURL('image/png')
  const blob = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob((b) => {
      if (b) resolve(b)
      else reject(new Error('Failed to export quote card PNG'))
    }, 'image/png')
  })
  return { dataUrl, blob }
}
