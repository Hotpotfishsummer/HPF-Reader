import { describe, expect, it } from 'vitest'
import { fitTextInCircle, textVisualWidth } from '../nodeLabelLayout'

describe('fitTextInCircle', () => {
  it('keeps short 2-char Chinese names on a single line with comfortable font size', () => {
    const res = fitTextInCircle('安娜', 28)
    expect(res.lines).toEqual(['安娜'])
    expect(res.fontSize).toBeGreaterThanOrEqual(13)
    expect(textVisualWidth(res.lines[0]!) * res.fontSize).toBeLessThanOrEqual(28 * 2 * 0.85)
  })

  it('wraps 4-char Chinese names like 琼斯太太 into two balanced lines inside the circle', () => {
    const res = fitTextInCircle('琼斯太太', 26)
    expect(res.lines).toEqual(['琼斯', '太太'])
    expect(res.fontSize).toBeGreaterThanOrEqual(10)
    for (const line of res.lines) {
      expect(textVisualWidth(line) * res.fontSize).toBeLessThanOrEqual(26 * 2 * 0.76)
    }
  })

  it('splits punctuated or spaced names cleanly at the separator', () => {
    const zh = fitTextInCircle('伊丽莎白·摩根', 28)
    expect(zh.lines).toEqual(['伊丽莎白', '摩根'])

    const en = fitTextInCircle('Christian Grey', 28)
    expect(en.lines).toEqual(['Christian', 'Grey'])
  })

  it('truncates extremely long names without overflowing the circle chord', () => {
    const res = fitTextInCircle('阿不思·珀西瓦尔·伍尔弗里克·布赖恩·邓布利多', 24)
    expect(res.lines.length).toBe(2)
    expect(res.lines.some((l) => l.endsWith('…'))).toBe(true)
    for (const line of res.lines) {
      expect(textVisualWidth(line) * res.fontSize).toBeLessThanOrEqual(24 * 2 * 0.82)
    }
  })
})
