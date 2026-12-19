import { beforeEach, describe, expect, it } from 'vitest'
import {
  readCachedRecap,
  recapCacheKey,
  shouldAutoShowRecap,
  writeCachedRecap,
} from '../useRecap'

const DAY = 86_400_000

describe('useRecap helpers', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('auto-triggers only when idle >= thresholdDays and progress >= 1%', () => {
    const now = 1_700_000_000_000
    expect(shouldAutoShowRecap(null, 0.3, 3, now)).toBe(false)
    expect(shouldAutoShowRecap(now - 2 * DAY, 0.3, 3, now)).toBe(false)
    expect(shouldAutoShowRecap(now - 3 * DAY, 0.005, 3, now)).toBe(false)
    expect(shouldAutoShowRecap(now - 4 * DAY, 0.3, 0, now)).toBe(false)
    expect(shouldAutoShowRecap(now - 3 * DAY, 0.01, 3, now)).toBe(true)
    expect(shouldAutoShowRecap(now - 10 * DAY, 0.55, 3, now)).toBe(true)
  })

  it('buckets recap cache keys by 0.5% progress and language', () => {
    expect(recapCacheKey('b1', 0.251, 'zh-CN')).toBe(recapCacheKey('b1', 0.252, 'zh-CN'))
    expect(recapCacheKey('b1', 0.251, 'zh-CN')).not.toBe(recapCacheKey('b1', 0.26, 'zh-CN'))
    expect(recapCacheKey('b1', 0.251, 'zh-CN')).not.toBe(recapCacheKey('b1', 0.251, 'en'))
  })

  it('round-trips cached recap entries', () => {
    writeCachedRecap('book-1', 0.4, 'zh-CN', {
      text: '上回书说到主角刚刚抵达北境。',
      characters: ['林清风', '顾沉舟'],
      chapterCount: 3,
      savedAt: 123456,
    })
    const hit = readCachedRecap('book-1', 0.401, 'zh-CN')
    expect(hit).not.toBeNull()
    expect(hit?.text).toContain('北境')
    expect(hit?.characters).toEqual(['林清风', '顾沉舟'])
    expect(hit?.chapterCount).toBe(3)
  })
})
