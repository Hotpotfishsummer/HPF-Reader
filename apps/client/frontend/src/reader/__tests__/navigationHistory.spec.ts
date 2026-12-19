import { describe, expect, it } from 'vitest'
import { useNavigationHistory } from '../useNavigationHistory'

describe('useNavigationHistory', () => {
  it('supports back and forward navigation after explicit jumps', () => {
    const nav = useNavigationHistory()
    expect(nav.canGoBack.value).toBe(false)
    expect(nav.canGoForward.value).toBe(false)

    nav.pushBeforeJump({ cfi: 'cfi-1', fraction: 0.1, chapterLabel: 'Ch 1', timestamp: 1000 })
    nav.pushBeforeJump({ cfi: 'cfi-2', fraction: 0.4, chapterLabel: 'Ch 4', timestamp: 5000 })
    expect(nav.canGoBack.value).toBe(true)
    expect(nav.lastBack.value?.cfi).toBe('cfi-2')

    const back1 = nav.goBack({ cfi: 'cfi-3', fraction: 0.8, chapterLabel: 'Ch 8', timestamp: 9000 })
    expect(back1?.cfi).toBe('cfi-2')
    expect(nav.canGoForward.value).toBe(true)

    const back2 = nav.goBack({ cfi: 'cfi-2', fraction: 0.4, chapterLabel: 'Ch 4', timestamp: 9500 })
    expect(back2?.cfi).toBe('cfi-1')
    expect(nav.canGoBack.value).toBe(false)

    const fwd = nav.goForward({ cfi: 'cfi-1', fraction: 0.1, chapterLabel: 'Ch 1', timestamp: 9800 })
    expect(fwd?.cfi).toBe('cfi-2')
    expect(nav.canGoBack.value).toBe(true)
  })

  it('deduplicates identical consecutive cfi entries and clears forward stack on new jump', () => {
    const nav = useNavigationHistory()
    nav.pushBeforeJump({ cfi: 'cfi-1', fraction: 0.1, chapterLabel: 'Ch 1', timestamp: 1000 })
    nav.pushBeforeJump({ cfi: 'cfi-1', fraction: 0.1, chapterLabel: 'Ch 1', timestamp: 2000 })
    expect(nav.backStack.value).toHaveLength(1)

    nav.goBack({ cfi: 'cfi-2', fraction: 0.5, chapterLabel: 'Ch 5', timestamp: 3000 })
    expect(nav.canGoForward.value).toBe(true)

    nav.pushBeforeJump({ cfi: 'cfi-3', fraction: 0.7, chapterLabel: 'Ch 7', timestamp: 4000 })
    expect(nav.canGoForward.value).toBe(false)
  })
})
