import { computed, ref } from 'vue'

export interface NavSnapshot {
  cfi: string
  fraction: number
  chapterLabel: string
  timestamp: number
}

const MAX_HISTORY = 50

/**
 * 阅读位置历史栈（类似浏览器后退/前进）。
 *
 * 仅在显式跳转（目录、搜索、书签、标注、问书引用、跨设备进度切换）前压栈，
 * 普通逐页翻页不污染历史栈。
 */
export function useNavigationHistory() {
  const backStack = ref<NavSnapshot[]>([])
  const forwardStack = ref<NavSnapshot[]>([])

  const canGoBack = computed(() => backStack.value.length > 0)
  const canGoForward = computed(() => forwardStack.value.length > 0)
  const lastBack = computed<NavSnapshot | null>(
    () => backStack.value[backStack.value.length - 1] ?? null,
  )

  function pushBeforeJump(current: NavSnapshot): void {
    if (!current.cfi && !Number.isFinite(current.fraction)) return
    const prev = backStack.value[backStack.value.length - 1]
    if (prev) {
      const sameCfi = prev.cfi !== '' && prev.cfi === current.cfi
      const nearFraction =
        Math.abs(prev.fraction - current.fraction) < 0.002 &&
        current.timestamp - prev.timestamp < 3000
      if (sameCfi || nearFraction) return
    }
    backStack.value.push({ ...current })
    if (backStack.value.length > MAX_HISTORY) {
      backStack.value.shift()
    }
    forwardStack.value = []
  }

  function goBack(current: NavSnapshot): NavSnapshot | null {
    const target = backStack.value.pop()
    if (!target) return null
    forwardStack.value.push({ ...current })
    if (forwardStack.value.length > MAX_HISTORY) {
      forwardStack.value.shift()
    }
    return target
  }

  function goForward(current: NavSnapshot): NavSnapshot | null {
    const target = forwardStack.value.pop()
    if (!target) return null
    backStack.value.push({ ...current })
    if (backStack.value.length > MAX_HISTORY) {
      backStack.value.shift()
    }
    return target
  }

  function reset(): void {
    backStack.value = []
    forwardStack.value = []
  }

  return {
    backStack,
    forwardStack,
    canGoBack,
    canGoForward,
    lastBack,
    pushBeforeJump,
    goBack,
    goForward,
    reset,
  }
}
