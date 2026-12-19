export interface FuzzyMatchResult {
  score: number
  indices: number[]
}

export interface HighlightSegment {
  text: string
  matched: boolean
}

/**
 * 轻量模糊匹配：
 * - 空查询直接匹配（score = 0）
 * - 优先连续子串匹配（首字母/词边界额外加权）
 * - 其次按顺序子序列匹配（适合英文首字母或跳字输入）
 */
export function fuzzyMatch(query: string, text: string): FuzzyMatchResult | null {
  const q = query.trim().toLowerCase()
  if (!q) return { score: 0, indices: [] }
  if (!text) return null

  const target = text.toLowerCase()

  // 1. 连续子串匹配（中文 / 英文词组体验最佳）
  const exactIdx = target.indexOf(q)
  if (exactIdx !== -1) {
    const indices: number[] = []
    for (let i = 0; i < q.length; i++) indices.push(exactIdx + i)
    let score = 100 + q.length * 4
    if (exactIdx === 0) score += 40
    else if (/[\s\-_/:·.,(（【]/.test(target[exactIdx - 1] ?? '')) score += 20
    if (q.length === target.length) score += 30
    score -= Math.min(exactIdx, 30) * 0.5
    return { score, indices }
  }

  // 2. 顺序子序列匹配
  const indices: number[] = []
  let qi = 0
  let consecutive = 0
  let score = 0

  for (let ti = 0; ti < target.length && qi < q.length; ti++) {
    if (target[ti] === q[qi]) {
      indices.push(ti)
      consecutive++
      score += 10 + consecutive * 3
      if (ti === 0) score += 15
      else if (/[\s\-_/:·.,(（【]/.test(target[ti - 1] ?? '')) score += 10
      qi++
    } else {
      consecutive = 0
    }
  }

  if (qi < q.length) return null
  // 越紧凑得分越高
  const span = (indices[indices.length - 1] ?? 0) - (indices[0] ?? 0) + 1
  score -= Math.max(0, span - q.length) * 0.8
  return { score, indices }
}

/** 将匹配索引切分为安全的高亮片段，避免使用 v-html。 */
export function highlightSegments(text: string, indices: readonly number[]): HighlightSegment[] {
  if (!text) return []
  if (indices.length === 0) return [{ text, matched: false }]

  const set = new Set(indices)
  const segments: HighlightSegment[] = []
  let current = ''
  let currentMatched = set.has(0)

  for (let i = 0; i < text.length; i++) {
    const isMatched = set.has(i)
    if (isMatched !== currentMatched) {
      if (current) segments.push({ text: current, matched: currentMatched })
      current = text[i] ?? ''
      currentMatched = isMatched
    } else {
      current += text[i] ?? ''
    }
  }
  if (current) segments.push({ text: current, matched: currentMatched })
  return segments
}
