import { onScopeDispose, ref, shallowRef } from 'vue'
import { fuzzyMatch } from './fuzzyMatch'

export type CommandGroup = 'recent' | 'reader' | 'toc' | 'book' | 'navigation' | 'system'

export interface CommandItem {
  id: string
  title: string
  subtitle?: string
  keywords?: string[]
  group: CommandGroup
  shortcut?: string
  badge?: string
  /** 主动作（Enter / 点击） */
  run: () => void | Promise<void>
  /** 副动作（Ctrl+Enter），例如：在右侧分屏打开该书 */
  runSecondary?: () => void | Promise<void>
  secondaryLabel?: string
}

export interface MatchedCommand {
  item: CommandItem
  score: number
  titleIndices: number[]
  isRecent: boolean
}

export type PaletteMode = 'all' | 'toc' | 'book' | 'command'

export type CommandProvider = () => CommandItem[]

const RECENT_STORAGE_KEY = 'hpf.commandPalette.recent.v1'
const MAX_RECENT = 6

const providers = shallowRef<Array<{ id: string; getItems: CommandProvider }>>([])
const recentIds = ref<string[]>(loadRecentIds())

export const commandPaletteOpen = ref(false)
export const commandPaletteInitialInput = ref('')

let onCloseFocusRestore: (() => void) | null = null

function loadRecentIds(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === 'string').slice(0, MAX_RECENT) : []
  } catch {
    return []
  }
}

function persistRecentIds(ids: readonly string[]): void {
  try {
    localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify(ids.slice(0, MAX_RECENT)))
  } catch {
    // 隐私模式或存储满时静默忽略
  }
}

export function recordRecentCommand(id: string): void {
  const next = [id, ...recentIds.value.filter((item) => item !== id)].slice(0, MAX_RECENT)
  recentIds.value = next
  persistRecentIds(next)
}

export function getRecentCommandIds(): readonly string[] {
  return recentIds.value
}

export function registerCommandProvider(id: string, getItems: CommandProvider): () => void {
  const next = providers.value.filter((p) => p.id !== id)
  next.push({ id, getItems })
  providers.value = next
  return () => {
    providers.value = providers.value.filter((p) => p.id !== id)
  }
}

/** 在组件/composable 作用域内注册命令提供者，离开作用域自动卸载。 */
export function useCommandProvider(id: string, getItems: CommandProvider): void {
  const unregister = registerCommandProvider(id, getItems)
  onScopeDispose(unregister)
}

export function collectRegisteredCommands(): CommandItem[] {
  const result: CommandItem[] = []
  for (const p of providers.value) {
    try {
      result.push(...p.getItems())
    } catch {
      // 单个 provider 异常不拖垮整个命令面板
    }
  }
  return result
}

export function setPaletteCloseFocusRestore(fn: (() => void) | null): void {
  onCloseFocusRestore = fn
}

export function openCommandPalette(initialInput = ''): void {
  commandPaletteInitialInput.value = initialInput
  commandPaletteOpen.value = true
}

export function closeCommandPalette(restoreFocus = true): void {
  if (!commandPaletteOpen.value) return
  commandPaletteOpen.value = false
  commandPaletteInitialInput.value = ''
  if (restoreFocus && onCloseFocusRestore) {
    const restore = onCloseFocusRestore
    queueMicrotask(() => restore())
  }
}

export function toggleCommandPalette(initialInput = ''): void {
  if (commandPaletteOpen.value) {
    closeCommandPalette(true)
  } else {
    openCommandPalette(initialInput)
  }
}

/** 解析前缀快捷模式：@ 跳章节 / # 搜书 / > 搜命令。 */
export function parsePaletteQuery(raw: string): { mode: PaletteMode; query: string } {
  const trimmed = raw.trimStart()
  if (trimmed.startsWith('@')) return { mode: 'toc', query: trimmed.slice(1).trim() }
  if (trimmed.startsWith('#')) return { mode: 'book', query: trimmed.slice(1).trim() }
  if (trimmed.startsWith('>')) return { mode: 'command', query: trimmed.slice(1).trim() }
  return { mode: 'all', query: trimmed.trim() }
}

const GROUP_PRIORITY: Record<CommandGroup, number> = {
  recent: 0,
  reader: 1,
  book: 2,
  navigation: 3,
  system: 4,
  toc: 5,
}

export function filterCommands(
  items: readonly CommandItem[],
  rawQuery: string,
  recent: readonly string[] = recentIds.value,
): MatchedCommand[] {
  const { mode, query } = parsePaletteQuery(rawQuery)
  const recentRank = new Map<string, number>()
  recent.forEach((id, idx) => recentRank.set(id, idx))

  const matched: MatchedCommand[] = []

  for (const item of items) {
    if (mode === 'toc' && item.group !== 'toc') continue
    if (mode === 'book' && item.group !== 'book') continue
    if (mode === 'command' && (item.group === 'book' || item.group === 'toc')) continue
    // 无前缀且无查询词时，不把几十上百条目录项塞满首屏（按 @ 或输入关键词再展示）
    if (mode === 'all' && !query && item.group === 'toc') continue

    const isRecent = recentRank.has(item.id)

    if (!query) {
      const base = isRecent ? 1000 - (recentRank.get(item.id) ?? 0) * 10 : 500 - GROUP_PRIORITY[item.group] * 40
      matched.push({ item, score: base, titleIndices: [], isRecent })
      continue
    }

    const titleHit = fuzzyMatch(query, item.title)
    const subtitleHit = item.subtitle ? fuzzyMatch(query, item.subtitle) : null
    let keywordScore = -Infinity
    if (item.keywords) {
      for (const kw of item.keywords) {
        const hit = fuzzyMatch(query, kw)
        if (hit && hit.score > keywordScore) keywordScore = hit.score
      }
    }

    if (!titleHit && !subtitleHit && keywordScore === -Infinity) continue

    const bestScore = Math.max(
      titleHit ? titleHit.score + 30 : -Infinity,
      subtitleHit ? subtitleHit.score + 5 : -Infinity,
      keywordScore,
    )
    const recentBonus = isRecent ? 12 : 0
    matched.push({
      item,
      score: bestScore + recentBonus,
      titleIndices: titleHit?.indices ?? [],
      isRecent,
    })
  }

  matched.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score
    return GROUP_PRIORITY[a.item.group] - GROUP_PRIORITY[b.item.group]
  })

  return matched.slice(0, 60)
}
