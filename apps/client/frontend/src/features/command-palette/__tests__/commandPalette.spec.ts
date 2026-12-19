import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import zhCN from '@/i18n/locales/zh-CN'
import en from '@/i18n/locales/en'
import { fuzzyMatch, highlightSegments } from '../fuzzyMatch'
import {
  collectRegisteredCommands,
  filterCommands,
  parsePaletteQuery,
  registerCommandProvider,
  type CommandItem,
} from '../commandRegistry'

describe('fuzzyMatch', () => {
  it('matches empty query with zero score', () => {
    expect(fuzzyMatch('', 'Hello')).toEqual({ score: 0, indices: [] })
  })

  it('scores prefix substring higher than middle substring', () => {
    const start = fuzzyMatch('三体', '三体全集')
    const mid = fuzzyMatch('三体', '刘慈欣·三体全集')
    expect(start).not.toBeNull()
    expect(mid).not.toBeNull()
    expect(start!.score).toBeGreaterThan(mid!.score)
  })

  it('supports subsequence matching and returns highlight indices', () => {
    const res = fuzzyMatch('cg', 'Character Graph')
    expect(res).not.toBeNull()
    expect(res!.indices).toEqual([0, 10])
    const segs = highlightSegments('Character Graph', res!.indices)
    expect(segs.filter((s) => s.matched).map((s) => s.text)).toEqual(['C', 'G'])
  })

  it('returns null when characters are missing', () => {
    expect(fuzzyMatch('xyz', 'HPF Reader')).toBeNull()
  })
})

describe('commandRegistry', () => {
  const sampleItems: CommandItem[] = [
    { id: 'book:1', title: '三体', subtitle: '刘慈欣', group: 'book', run: () => {} },
    { id: 'toc:0', title: '第一章 科学边界', group: 'toc', run: () => {} },
    { id: 'reader:theme', title: '切换夜间模式', keywords: ['dark', 'theme'], group: 'reader', run: () => {} },
    { id: 'nav:settings', title: '打开设置', group: 'navigation', run: () => {} },
  ]

  it('parses prefix modes correctly', () => {
    expect(parsePaletteQuery('@第一章')).toEqual({ mode: 'toc', query: '第一章' })
    expect(parsePaletteQuery('#三体')).toEqual({ mode: 'book', query: '三体' })
    expect(parsePaletteQuery('>主题')).toEqual({ mode: 'command', query: '主题' })
    expect(parsePaletteQuery('  三体')).toEqual({ mode: 'all', query: '三体' })
  })

  it('hides toc items on empty query in all mode, but shows them in @ mode', () => {
    const allEmpty = filterCommands(sampleItems, '', [])
    expect(allEmpty.some((m) => m.item.group === 'toc')).toBe(false)

    const tocEmpty = filterCommands(sampleItems, '@', [])
    expect(tocEmpty.map((m) => m.item.id)).toEqual(['toc:0'])
  })

  it('filters by # book mode and > command mode', () => {
    expect(filterCommands(sampleItems, '#三体', []).map((m) => m.item.id)).toEqual(['book:1'])
    expect(filterCommands(sampleItems, '>dark', []).map((m) => m.item.id)).toEqual(['reader:theme'])
  })

  it('boosts recent commands on empty query', () => {
    const matched = filterCommands(sampleItems, '', ['nav:settings'])
    expect(matched[0]?.item.id).toBe('nav:settings')
    expect(matched[0]?.isRecent).toBe(true)
  })

  it('registers and unregisters dynamic providers cleanly', () => {
    const unregister = registerCommandProvider('test-provider', () => [
      { id: 'dyn:1', title: '动态命令', group: 'reader', run: () => {} },
    ])
    expect(collectRegisteredCommands().some((c) => c.id === 'dyn:1')).toBe(true)
    unregister()
    expect(collectRegisteredCommands().some((c) => c.id === 'dyn:1')).toBe(false)
  })
})

describe('commandPalette i18n messages', () => {
  it('compiles all commandPalette messages without vue-i18n syntax errors (e.g. unescaped @)', () => {
    const i18n = createI18n({
      legacy: false,
      locale: 'zh-CN',
      messages: { 'zh-CN': zhCN, en },
    })
    for (const locale of ['zh-CN', 'en'] as const) {
      i18n.global.locale.value = locale
      const keys = Object.keys(zhCN.commandPalette)
      for (const key of keys) {
        const rendered = i18n.global.t(`commandPalette.${key}`)
        expect(rendered).toBeTruthy()
      }
      expect(i18n.global.t('commandPalette.placeholder')).toContain('@')
    }
  })
})
