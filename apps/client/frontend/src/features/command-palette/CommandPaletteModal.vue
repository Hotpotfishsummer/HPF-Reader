<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  BookOpen,
  Columns2,
  Compass,
  Hash,
  ListTree,
  Moon,
  RefreshCw,
  Search,
  Settings,
  Sparkles,
  Sun,
  Terminal,
} from 'lucide-vue-next'
import { usePlatform } from '@/platform'
import type { BookRecord } from '@/platform/types'
import { useSettingsStore } from '@/stores/settings'
import { useAuthStore } from '@/stores/auth'
import { useSyncStatus } from '@/features/sync/composables/useSyncStatus'
import { useViewport } from '@/app/useViewport'
import { normalizeKey } from '@/reader/pageTurnInput'
import { highlightSegments } from './fuzzyMatch'
import {
  closeCommandPalette,
  collectRegisteredCommands,
  commandPaletteInitialInput,
  commandPaletteOpen,
  filterCommands,
  getRecentCommandIds,
  parsePaletteQuery,
  recordRecentCommand,
  toggleCommandPalette,
  type CommandGroup,
  type CommandItem,
  type MatchedCommand,
} from './commandRegistry'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const platform = usePlatform()
const settings = useSettingsStore()
const auth = useAuthStore()
const sync = useSyncStatus()
const viewport = useViewport()

const inputRef = ref<HTMLInputElement | null>(null)
const listRef = ref<HTMLElement | null>(null)
const rawQuery = ref('')
const activeIndex = ref(0)
const books = ref<BookRecord[]>([])
const booksLoading = ref(false)

const canSplitDesktop = computed(() => viewport.value.width >= 1024)
const parsed = computed(() => parsePaletteQuery(rawQuery.value))

async function refreshBooks(): Promise<void> {
  booksLoading.value = true
  try {
    books.value = await platform.library.listBooks()
  } catch {
    books.value = []
  } finally {
    booksLoading.value = false
  }
}

function openBookInReader(bookId: string): void {
  const split = typeof route.query['split'] === 'string' ? route.query['split'] : undefined
  if (route.name === 'reader' && split && split !== bookId) {
    void router.push({ name: 'reader', params: { bookId }, query: { split } })
  } else {
    void router.push({ name: 'reader', params: { bookId } })
  }
}

function openBookInSplitRight(bookId: string): void {
  if (route.name === 'reader') {
    const primaryId = String(route.params['bookId'] ?? '')
    if (primaryId) {
      void router.push({ name: 'reader', params: { bookId: primaryId }, query: { ...route.query, split: bookId } })
      return
    }
  }
  void router.push({ name: 'reader', params: { bookId } })
}

const builtInCommands = computed<CommandItem[]>(() => {
  const list: CommandItem[] = [
    {
      id: 'nav.library',
      title: t('commandPalette.goLibrary'),
      subtitle: t('app.library'),
      keywords: ['library', 'books', 'home', 'shuku', '书库', '首页'],
      group: 'navigation',
      run: () => { void router.push('/') },
    },
    {
      id: 'nav.discover',
      title: t('commandPalette.goDiscover'),
      subtitle: t('app.discover'),
      keywords: ['discover', 'opds', 'store', 'clip', 'rss', 'faxian', '发现', '书源', '剪藏'],
      group: 'navigation',
      run: () => { void router.push('/discover') },
    },
    {
      id: 'nav.notes',
      title: t('commandPalette.goNotes'),
      subtitle: t('app.notes'),
      keywords: ['notes', 'highlights', 'stats', 'heatmap', 'obsidian', 'anki', 'biji', 'tongji', '笔记', '统计', '热力图'],
      group: 'navigation',
      run: () => { void router.push('/notes') },
    },
    {
      id: 'nav.settings',
      title: t('commandPalette.goSettings'),
      subtitle: t('app.settings'),
      keywords: ['settings', 'preferences', 'shezhi', '设置', '偏好'],
      group: 'navigation',
      run: () => { void router.push('/settings') },
    },
    {
      id: 'sys.theme.toggle',
      title:
        settings.effectiveTheme === 'dark'
          ? t('commandPalette.switchLightTheme')
          : t('commandPalette.switchDarkTheme'),
      subtitle: t('settings.theme'),
      keywords: ['theme', 'dark', 'light', 'night', 'zhuti', '主题', '夜间', '深色', '浅色'],
      group: 'system',
      run: () => {
        settings.setTheme(settings.effectiveTheme === 'dark' ? 'light' : 'dark')
      },
    },
  ]

  if (auth.isAuthenticated) {
    list.push({
      id: 'sys.sync.now',
      title: t('commandPalette.syncNow'),
      subtitle: t(`sync.${sync.state.value.phase}`),
      keywords: ['sync', 'cloud', 'tongbu', '同步', '云端'],
      group: 'system',
      run: () => { void sync.syncNow() },
    })
  }

  for (const book of books.value) {
    const item: CommandItem = {
      id: `book:${book.id}`,
      title: book.title || book.id,
      subtitle: book.author || undefined,
      badge: (book.format || 'epub').toUpperCase(),
      keywords: [book.title, book.author, book.format, 'book', '打开', '书籍'].filter(Boolean),
      group: 'book',
      run: () => openBookInReader(book.id),
    }
    if (canSplitDesktop.value && route.name === 'reader') {
      item.runSecondary = () => openBookInSplitRight(book.id)
      item.secondaryLabel = t('commandPalette.openInSplit')
    }
    list.push(item)
  }

  return list
})

const allCommands = computed<CommandItem[]>(() => [
  ...collectRegisteredCommands(),
  ...builtInCommands.value,
])

const results = computed<MatchedCommand[]>(() =>
  filterCommands(allCommands.value, rawQuery.value, getRecentCommandIds()),
)

const activeMatched = computed<MatchedCommand | null>(() => results.value[activeIndex.value] ?? null)

watch(results, (next) => {
  if (activeIndex.value >= next.length) {
    activeIndex.value = Math.max(0, next.length - 1)
  }
})

watch(commandPaletteOpen, async (open) => {
  if (!open) return
  rawQuery.value = commandPaletteInitialInput.value
  activeIndex.value = 0
  void refreshBooks()
  await nextTick()
  inputRef.value?.focus()
  inputRef.value?.select()
})

function scrollActiveIntoView(): void {
  nextTick(() => {
    const container = listRef.value
    if (!container) return
    const el = container.querySelector<HTMLElement>(`[data-cmd-index="${activeIndex.value}"]`)
    el?.scrollIntoView({ block: 'nearest' })
  })
}

function execute(entry: MatchedCommand | null, secondary = false): void {
  if (!entry) return
  const fn = secondary && entry.item.runSecondary ? entry.item.runSecondary : entry.item.run
  // 目录项与具体某本书切完后不需要污染最近命令（但书和命令可以记录）
  if (entry.item.group !== 'toc') {
    recordRecentCommand(entry.item.id)
  }
  closeCommandPalette(false)
  void fn()
}

function onInputKeydown(event: KeyboardEvent): void {
  const key = normalizeKey(event)
  if (key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    closeCommandPalette(true)
    return
  }
  if (key === 'ArrowDown' || key === 'Ctrl+N') {
    event.preventDefault()
    if (results.value.length > 0) {
      activeIndex.value = (activeIndex.value + 1) % results.value.length
      scrollActiveIntoView()
    }
    return
  }
  if (key === 'ArrowUp' || key === 'Ctrl+P') {
    event.preventDefault()
    if (results.value.length > 0) {
      activeIndex.value = (activeIndex.value - 1 + results.value.length) % results.value.length
      scrollActiveIntoView()
    }
    return
  }
  if (key === 'Ctrl+Enter') {
    event.preventDefault()
    execute(activeMatched.value, true)
    return
  }
  if (key === 'Enter') {
    event.preventDefault()
    execute(activeMatched.value, false)
  }
}

function onGlobalKeydown(event: KeyboardEvent): void {
  if (normalizeKey(event) === 'Ctrl+K') {
    event.preventDefault()
    event.stopPropagation()
    toggleCommandPalette()
  }
}

function onCustomToggle(event: Event): void {
  const detail = (event as CustomEvent<{ prefix?: string } | undefined>).detail
  toggleCommandPalette(detail?.prefix ?? '')
}

function groupLabel(group: CommandGroup): string {
  switch (group) {
    case 'recent':
      return t('commandPalette.groupRecent')
    case 'reader':
      return t('commandPalette.groupReader')
    case 'toc':
      return t('commandPalette.groupToc')
    case 'book':
      return t('commandPalette.groupBook')
    case 'navigation':
      return t('commandPalette.groupNav')
    case 'system':
      return t('commandPalette.groupSystem')
  }
}

function showGroupHeader(idx: number): boolean {
  const current = results.value[idx]
  if (!current) return false
  if (idx === 0) return true
  const prev = results.value[idx - 1]
  if (!prev) return true
  const curGroup = current.isRecent && !parsed.value.query && parsed.value.mode === 'all' ? 'recent' : current.item.group
  const prevGroup = prev.isRecent && !parsed.value.query && parsed.value.mode === 'all' ? 'recent' : prev.item.group
  return curGroup !== prevGroup
}

function displayGroupFor(entry: MatchedCommand): CommandGroup {
  if (entry.isRecent && !parsed.value.query && parsed.value.mode === 'all') return 'recent'
  return entry.item.group
}

function setPrefix(prefix: string): void {
  rawQuery.value = prefix
  activeIndex.value = 0
  inputRef.value?.focus()
}

onMounted(() => {
  window.addEventListener('keydown', onGlobalKeydown, { capture: true })
  window.addEventListener('hpf:command-palette-toggle', onCustomToggle)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onGlobalKeydown, { capture: true })
  window.removeEventListener('hpf:command-palette-toggle', onCustomToggle)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="t-fade">
      <div
        v-if="commandPaletteOpen"
        data-testid="command-palette-backdrop"
        class="fixed inset-0 z-[100] flex items-start justify-center bg-black/45 px-4 pt-[11vh] backdrop-blur-[2px]"
        @mousedown.self="closeCommandPalette(true)"
      >
        <div
          role="dialog"
          aria-modal="true"
          :aria-label="t('commandPalette.title')"
          data-testid="command-palette"
          class="flex w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-2xl"
        >
          <!-- 搜索输入栏 -->
          <div class="flex items-center gap-2.5 border-b border-[var(--color-border-subtle)] px-4 py-3">
            <Search aria-hidden="true" class="h-4 w-4 shrink-0 text-[var(--color-text-tertiary)]" />
            <input
              ref="inputRef"
              v-model="rawQuery"
              data-testid="command-palette-input"
              type="text"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('commandPalette.placeholder')"
              class="min-w-0 flex-1 bg-transparent text-sm text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:outline-none"
              @keydown="onInputKeydown"
            />
            <div class="hidden items-center gap-1 sm:flex">
              <button
                type="button"
                class="rounded-md px-1.5 py-0.5 text-[11px] font-medium transition"
                :class="parsed.mode === 'book' ? 'bg-[var(--color-accent)]/15 text-[var(--color-accent)]' : 'text-[var(--color-text-tertiary)] hover:bg-[var(--color-surface-sunken)]'"
                @click="setPrefix('#')"
              >
                # {{ t('commandPalette.modeBook') }}
              </button>
              <button
                v-if="route.name === 'reader'"
                type="button"
                class="rounded-md px-1.5 py-0.5 text-[11px] font-medium transition"
                :class="parsed.mode === 'toc' ? 'bg-[var(--color-accent)]/15 text-[var(--color-accent)]' : 'text-[var(--color-text-tertiary)] hover:bg-[var(--color-surface-sunken)]'"
                @click="setPrefix('@')"
              >
                @ {{ t('commandPalette.modeToc') }}
              </button>
              <button
                type="button"
                class="rounded-md px-1.5 py-0.5 text-[11px] font-medium transition"
                :class="parsed.mode === 'command' ? 'bg-[var(--color-accent)]/15 text-[var(--color-accent)]' : 'text-[var(--color-text-tertiary)] hover:bg-[var(--color-surface-sunken)]'"
                @click="setPrefix('>')"
              >
                &gt; {{ t('commandPalette.modeCommand') }}
              </button>
            </div>
            <kbd class="rounded border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-text-tertiary)]">
              Esc
            </kbd>
          </div>

          <!-- 结果列表 -->
          <div
            ref="listRef"
            data-testid="command-palette-list"
            class="max-h-[55vh] overflow-y-auto p-2"
          >
            <div
              v-if="results.length === 0"
              class="px-4 py-10 text-center text-sm text-[var(--color-text-tertiary)]"
            >
              {{ booksLoading ? t('commandPalette.loading') : t('commandPalette.empty') }}
            </div>

            <template v-for="(entry, idx) in results" :key="entry.item.id">
              <div
                v-if="showGroupHeader(idx)"
                class="px-2.5 pb-1 pt-2 text-[11px] font-semibold tracking-wide text-[var(--color-text-tertiary)] first:pt-1"
              >
                {{ groupLabel(displayGroupFor(entry)) }}
              </div>
              <button
                type="button"
                :data-cmd-index="idx"
                :data-cmd-id="entry.item.id"
                class="flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-left text-sm transition-colors"
                :class="
                  idx === activeIndex
                    ? 'bg-[var(--color-accent)]/12 text-[var(--color-text-primary)]'
                    : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]/70'
                "
                @mouseenter="activeIndex = idx"
                @click="execute(entry, false)"
              >
                <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-[var(--color-surface-sunken)] text-[var(--color-text-secondary)]">
                  <BookOpen v-if="entry.item.group === 'book'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <ListTree v-else-if="entry.item.group === 'toc'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Compass v-else-if="entry.item.id === 'nav.discover'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Settings v-else-if="entry.item.id === 'nav.settings'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <RefreshCw v-else-if="entry.item.id === 'sys.sync.now'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Sun v-else-if="entry.item.id === 'sys.theme.toggle' && settings.effectiveTheme === 'dark'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Moon v-else-if="entry.item.id === 'sys.theme.toggle'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Columns2 v-else-if="entry.item.id.includes('split')" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Sparkles v-else-if="entry.item.group === 'reader'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Hash v-else-if="entry.item.group === 'navigation'" class="h-3.5 w-3.5" aria-hidden="true" />
                  <Terminal v-else class="h-3.5 w-3.5" aria-hidden="true" />
                </span>

                <div class="min-w-0 flex-1">
                  <div class="truncate font-medium text-[var(--color-text-primary)]">
                    <template v-for="(seg, sIdx) in highlightSegments(entry.item.title, entry.titleIndices)" :key="sIdx">
                      <mark
                        v-if="seg.matched"
                        class="rounded-sm bg-[var(--color-accent)]/20 px-0.5 text-[var(--color-accent)]"
                      >{{ seg.text }}</mark>
                      <span v-else>{{ seg.text }}</span>
                    </template>
                  </div>
                  <div v-if="entry.item.subtitle" class="truncate text-xs text-[var(--color-text-tertiary)]">
                    {{ entry.item.subtitle }}
                  </div>
                </div>

                <span
                  v-if="entry.item.badge"
                  class="shrink-0 rounded bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-text-tertiary)]"
                >
                  {{ entry.item.badge }}
                </span>

                <button
                  v-if="entry.item.runSecondary && idx === activeIndex"
                  type="button"
                  data-testid="command-palette-secondary"
                  class="shrink-0 rounded-md border border-[var(--color-accent)]/40 bg-[var(--color-accent)]/10 px-2 py-0.5 text-[11px] font-medium text-[var(--color-accent)] transition hover:bg-[var(--color-accent)]/20"
                  @click.stop="execute(entry, true)"
                >
                  {{ entry.item.secondaryLabel || t('commandPalette.openInSplit') }}
                </button>

                <kbd
                  v-else-if="entry.item.shortcut"
                  class="shrink-0 rounded border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-text-tertiary)]"
                >
                  {{ entry.item.shortcut }}
                </kbd>
              </button>
            </template>
          </div>

          <!-- 底部键盘提示条 -->
          <div class="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--color-border-subtle)] bg-[var(--color-surface)]/70 px-4 py-2 text-[11px] text-[var(--color-text-tertiary)]">
            <div class="flex items-center gap-3">
              <span><kbd class="font-sans">↑↓</kbd> {{ t('commandPalette.hintMove') }}</span>
              <span><kbd class="font-sans">↵</kbd> {{ t('commandPalette.hintRun') }}</span>
              <span v-if="activeMatched?.item.runSecondary" class="text-[var(--color-accent)]">
                <kbd class="font-sans">Ctrl+↵</kbd> {{ activeMatched.item.secondaryLabel || t('commandPalette.openInSplit') }}
              </span>
            </div>
            <div class="hidden items-center gap-2 sm:flex">
              <span><code>@</code> {{ t('commandPalette.modeToc') }}</span>
              <span><code>#</code> {{ t('commandPalette.modeBook') }}</span>
              <span><code>&gt;</code> {{ t('commandPalette.modeCommand') }}</span>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
