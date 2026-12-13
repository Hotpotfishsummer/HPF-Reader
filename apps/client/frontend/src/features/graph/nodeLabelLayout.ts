/**
 * 圆形节点内接文本排版算法（纯函数，无 DOM 测量依赖）。
 *
 * 目标：将任意长度的中英文人名通过「智能断行（1~2 行）+ 动态字号计算」
 * 居中塞进半径为 radius 的圆形节点内，避免溢出圆框或字号过小。
 */

export interface FittedCircleText {
  /** 排布后的文本行（1 或 2 行）。 */
  lines: string[]
  /** 推荐基础字号（未乘画布 scale）。 */
  fontSize: number
  /** 行高（px，未乘画布 scale）。 */
  lineHeight: number
}

/** 估算单个字符的视觉宽度系数（以 1em 全角汉字为 1.0）。 */
export function charVisualWidth(ch: string): number {
  const code = ch.charCodeAt(0)
  // 空白字符
  if (ch === ' ') return 0.34
  // 常见窄标点与中点
  if (ch === '·' || ch === '•' || ch === '.' || ch === ',' || ch === '-' || ch === "'" || ch === '’') {
    return 0.42
  }
  // ASCII 字母与数字
  if (code <= 0x007f) {
    if (ch >= 'A' && ch <= 'Z') return 0.68
    return 0.56
  }
  // CJK 及其他全角字符
  return 1.0
}

export function textVisualWidth(text: string): number {
  let sum = 0
  for (let i = 0; i < text.length; i++) {
    sum += charVisualWidth(text[i] ?? '')
  }
  return sum
}

/** 按指定最大视觉宽度截断字符串并附加省略号。 */
function truncateToVisualWidth(text: string, maxEm: number): string {
  const ellipsisEm = 0.85
  if (textVisualWidth(text) <= maxEm) return text
  const budget = Math.max(0.8, maxEm - ellipsisEm)
  let acc = 0
  let out = ''
  for (let i = 0; i < text.length; i++) {
    const ch = text[i] ?? ''
    const w = charVisualWidth(ch)
    if (acc + w > budget) break
    out += ch
    acc += w
  }
  return (out.trim() || text.slice(0, 1)) + '…'
}

/**
 * 为名称生成 2 行拆分候选：
 * 1. 优先按分隔符（空格 / 中点 / 连字符 / 问号等）断行；
 * 2. 否则按视觉宽度中点均衡断行（如「琼斯太太」→「琼斯」/「太太」，「罗宾森太太」→「罗宾森」/「太太」）。
 */
function splitIntoTwoLines(name: string): [string, string] | null {
  const trimmed = name.trim()
  if (trimmed.length < 3) return null

  // 1. 分隔符优先断行
  const sepIndices: number[] = []
  for (let i = 1; i < trimmed.length - 1; i++) {
    const ch = trimmed[i] ?? ''
    if (ch === ' ' || ch === '·' || ch === '•' || ch === '-' || ch === '.' || ch === '?' || ch === '？' || ch === '・') {
      sepIndices.push(i)
    }
  }
  const totalW = textVisualWidth(trimmed)
  if (sepIndices.length > 0) {
    let bestIdx = sepIndices[0] ?? 1
    let bestDiff = Infinity
    for (const idx of sepIndices) {
      const left = trimmed.slice(0, idx).trim()
      const right = trimmed.slice(idx + 1).trim()
      if (!left || !right) continue
      const diff = Math.abs(textVisualWidth(left) - textVisualWidth(right))
      if (diff < bestDiff) {
        bestDiff = diff
        bestIdx = idx
      }
    }
    const left = trimmed.slice(0, bestIdx).trim()
    const right = trimmed.slice(bestIdx + 1).trim()
    if (left && right) return [left, right]
  }

  // 2. 按视觉宽度中点均衡切分
  const half = totalW / 2
  let bestCut = Math.ceil(trimmed.length / 2)
  let bestScore = Infinity
  let acc = 0
  for (let i = 1; i < trimmed.length; i++) {
    acc += charVisualWidth(trimmed[i - 1] ?? '')
    const leftW = acc
    const rightW = totalW - acc
    // 略微偏好上行 >= 下行（如 3+2 优于 2+3）
    const penalty = leftW < rightW ? 0.15 : 0
    const score = Math.abs(leftW - half) + penalty
    if (score < bestScore) {
      bestScore = score
      bestCut = i
    }
  }
  const left = trimmed.slice(0, bestCut).trim()
  const right = trimmed.slice(bestCut).trim()
  if (!left || !right) return null
  return [left, right]
}

/**
 * 计算将人物名称排布在半径为 radius 的圆内的最佳方案。
 * 比较「单行」与「两行」各自在圆形内接弦长约束下的最大可用字号，择优返回；
 * 若名字极长，在最小可读字号下对两行做优雅省略截断。
 */
export function fitTextInCircle(name: string, radius: number): FittedCircleText {
  const cleaned = name.trim() || '?'
  const safeR = Math.max(12, radius)

  const minFont = 7
  const maxFontSingle = Math.min(16, safeR * 0.56)
  const maxFontDouble = Math.min(13.5, safeR * 0.44)
  const lineHeightRatio = 1.18

  // 方案 A：单行（穿过圆心，可用宽约 2 * r * 0.84）
  const singleWidth = Math.max(0.6, textVisualWidth(cleaned))
  const singleMaxChord = safeR * 2 * 0.84
  const singleFont = Math.min(maxFontSingle, singleMaxChord / singleWidth)

  // 方案 B：两行（上下两行各偏移 ~0.58 * fontSize，安全内接弦长约 2 * r * 0.80）
  const twoLines = splitIntoTwoLines(cleaned)
  let doubleFont = 0
  if (twoLines !== null) {
    const maxLineEm = Math.max(textVisualWidth(twoLines[0]), textVisualWidth(twoLines[1]), 0.6)
    const doubleMaxChord = safeR * 2 * 0.80
    const maxByHeight = (safeR * 2 * 0.74) / (2 * lineHeightRatio)
    doubleFont = Math.min(maxFontDouble, doubleMaxChord / maxLineEm, maxByHeight)
  }

  // 选择字号更大、视觉更均衡的方案（3 字及以下若单行已经够大，优先单行不拆字）
  const preferSingle =
    twoLines === null ||
    (singleWidth <= 3.1 && singleFont >= Math.max(minFont + 1, doubleFont * 0.92)) ||
    singleFont >= doubleFont

  if (preferSingle && singleFont >= minFont) {
    const fontSize = Math.round(singleFont * 10) / 10
    return {
      lines: [cleaned],
      fontSize,
      lineHeight: fontSize * lineHeightRatio,
    }
  }

  if (twoLines !== null && doubleFont >= minFont) {
    const fontSize = Math.round(doubleFont * 10) / 10
    return {
      lines: [twoLines[0], twoLines[1]],
      fontSize,
      lineHeight: fontSize * lineHeightRatio,
    }
  }

  // 兜底：极长名字，使用两行 + 最小字号 + 末尾截断
  const fontSize = Math.round(minFont * 10) / 10
  const maxEmPerLine = (safeR * 2 * 0.80) / fontSize
  if (twoLines !== null) {
    return {
      lines: [
        truncateToVisualWidth(twoLines[0], maxEmPerLine),
        truncateToVisualWidth(twoLines[1], maxEmPerLine),
      ],
      fontSize,
      lineHeight: fontSize * lineHeightRatio,
    }
  }
  return {
    lines: [truncateToVisualWidth(cleaned, (safeR * 2 * 0.84) / fontSize)],
    fontSize,
    lineHeight: fontSize * lineHeightRatio,
  }
}
