<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { BookOpen, Columns2, Search, X } from 'lucide-vue-next'
import ReaderPane from './ReaderPane.vue'
import { useViewport } from '@/app/useViewport'
import { usePlatform } from '@/platform'
import type { BookRecord } from '@/platform/types'
import { useSettingsStore } from '@/stores/settings'
import { normalizeKey } from './pageTurnInput'
import {
  openCommandPalette,
  setPaletteCloseFocusRestore,
  useCommandProvider,
  type CommandItem,
} from '@/features/command-palette/commandRegistry'
import { fuzzyMatch } from '@/features/command-palette/fuzzyMatch'

const SPLIT_RATIO_STORAGE_KEY = 'hpf.reader.splitRatio.v1'
const MIN_SPLIT_RATIO = 0.28
const MAX_SPLIT_RATIO = 0.72
const SPLIT_ENABLE_WIDTH = 1024
const SPLIT_COLLAPSE_WIDTH = 900

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const viewport = useViewport()
const platform = usePlatform()
const settings = useSettingsStore()

const primaryBookId = computed(() => String(route.params['bookId'] ?? ''))
const splitBookId = computed(() => {
  const raw = route.query['split']
  return typeof raw === 'string' && raw.trim() ? raw.trim() : ''
})

const canSplit = computed(() => viewport.value.width >= SPLIT_ENABLE_WIDTH)
const splitCollapsed = computed(() => viewport.value.width < SPLIT_COLLAPSE_WIDTH)

/** 右侧分屏挑书抽屉：点击工具栏分屏按钮但还没选右书时打开。 */
const splitPickerOpen = ref(false)
const pickerQuery = ref('')
const pickerBooks = ref<BookRecord[]>([])
const pickerLoading = ref(false)

/** 当前真正处于双栏分屏态（含右栏阅读或右栏挑书）。 */
const isSplitActive = computed(() => !splitCollapsed.value && (Boolean(splitBookId.value) || splitPickerOpen.value))
/** 仅当右侧有真实书籍且未折叠时算“双书已打开”。 */
const hasRightBook = computed(() => Boolean(splitBookId.value) && !splitCollapsed.value)
const rightReadOnlyProgress = computed(
  () => Boolean(splitBookId.value) && splitBookId.value === primaryBookId.value,
)

const activePane = ref<'left' | 'right'>('left')
const workspaceRef = ref<HTMLElement | null>(null)
const leftPaneRef = ref<InstanceType<typeof ReaderPane> | null>(null)
const rightPaneRef = ref<InstanceType<typeof ReaderPane> | null>(null)

const splitRatio = ref<number>(loadSplitRatio())
const dragging = ref(false)

function loadSplitRatio(): number {
  try {
    const raw = Number(localStorage.getItem(SPLIT_RATIO_STORAGE_KEY))
    if (Number.isFinite(raw) && raw >= MIN_SPLIT_RATIO && raw <= MAX_SPLIT_RATIO) return raw
  } catch {
    // 忽略存储不可用
  }
  return 0.5
}

function setSplitRatio(next: number): void {
  const clamped = Math.min(MAX_SPLIT_RATIO, Math.max(MIN_SPLIT_RATIO, Math.round(next * 1000) / 1000))
  splitRatio.value = clamped
  try {
    localStorage.setItem(SPLIT_RATIO_STORAGE_KEY, String(clamped))
  } catch {
    // 忽略存储不可用
  }
}

watch(hasRightBook, (open) => {
  if (!open) activePane.value = 'left'
  if (open) splitPickerOpen.value = false
})

async function loadPickerBooks(): Promise<void> {
  pickerLoading.value = true
  try {
    pickerBooks.value = await platform.library.listBooks()
  } catch {
    pickerBooks.value = []
  } finally {
    pickerLoading.value = false
  }
}

const filteredPickerBooks = computed(() => {
  const q = pickerQuery.value.trim()
  if (!q) return pickerBooks.value
  return pickerBooks.value.filter(
    (b) => fuzzyMatch(q, b.title || b.id) !== null || fuzzyMatch(q, b.author || '') !== null,
  )
})

function openSplitBook(bookId: string): void {
  splitPickerOpen.value = false
  pickerQuery.value = ''
  activePane.value = 'right'
  void router.replace({
    name: 'reader',
    params: { bookId: primaryBookId.value },
    query: { ...route.query, split: bookId },
  })
}

function closeSplit(): void {
  splitPickerOpen.value = false
  activePane.value = 'left'
  if (!splitBookId.value) return
  const nextQuery = { ...route.query }
  delete nextQuery['split']
  void router.replace({
    name: 'reader',
    params: { bookId: primaryBookId.value },
    query: nextQuery,
  })
}

function toggleSplit(): void {
  if (!canSplit.value) return
  if (splitBookId.value || splitPickerOpen.value) {
    closeSplit()
    return
  }
  splitPickerOpen.value = true
  void loadPickerBooks()
}

function swapSplitPanes(): void {
  if (!splitBookId.value || splitBookId.value === primaryBookId.value) return
  const left = primaryBookId.value
  const right = splitBookId.value
  void router.replace({
    name: 'reader',
    params: { bookId: right },
    query: { ...route.query, split: left },
  })
}

function focusPane(pane: 'left' | 'right'): void {
  if (pane === 'right' && !hasRightBook.value) return
  activePane.value = pane
  if (pane === 'left') leftPaneRef.value?.focusReadingArea()
  else rightPaneRef.value?.focusReadingArea()
}

function activePaneInstance(): InstanceType<typeof ReaderPane> | null {
  if (activePane.value === 'right' && hasRightBook.value) return rightPaneRef.value
  return leftPaneRef.value
}

// ---- 拖拽调整左右分屏比例 ----
function onSplitterPointerDown(event: PointerEvent): void {
  if (event.button !== 0) return
  const box = workspaceRef.value?.getBoundingClientRect()
  if (!box || box.width <= 0) return
  event.preventDefault()
  dragging.value = true

  const onMove = (moveEvent: PointerEvent): void => {
    const ratio = (moveEvent.clientX - box.left) / box.width
    setSplitRatio(ratio)
  }
  const onUp = (): void => {
    dragging.value = false
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    window.removeEventListener('pointercancel', onUp)
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
  window.addEventListener('pointercancel', onUp)
}

// ---- 工作区级分屏快捷键 ----
function onWorkspaceKeydown(event: KeyboardEvent): void {
  const key = normalizeKey(event)
  if (!key) return
  if (key === 'Ctrl+\\') {
    event.preventDefault()
    toggleSplit()
    return
  }
  if (key === 'Alt+1') {
    event.preventDefault()
    focusPane('left')
    return
  }
  if (key === 'Alt+2' && hasRightBook.value) {
    event.preventDefault()
    focusPane('right')
    return
  }
  if (key === 'Ctrl+Shift+X' && hasRightBook.value) {
    event.preventDefault()
    swapSplitPanes()
  }
}

// ---- 注册阅读器作用域的 Ctrl+K 命令与目录项 ----
useCommandProvider('reader-workspace', (): CommandItem[] => {
  const pane = activePaneInstance()
  const items: CommandItem[] = []

  if (pane) {
    const paneTitle = pane.getBookTitle()
    items.push(
      {
        id: 'reader.search',
        title: t('commandPalette.toggleSearch'),
        subtitle: paneTitle,
        keywords: ['search', 'find', 'sousuo', '搜索', '查找'],
        shortcut: 'Ctrl+F',
        group: 'reader',
        run: () => pane.toggleSearch(),
      },
      {
        id: 'reader.toc',
        title: t('commandPalette.toggleToc'),
        subtitle: paneTitle,
        keywords: ['toc', 'chapters', 'mulu', '目录', '章节'],
        group: 'reader',
        run: () => pane.toggleToc(),
      },
      {
        id: 'reader.graph',
        title: t('commandPalette.toggleGraph'),
        subtitle: paneTitle,
        keywords: ['graph', 'character', 'renwu', 'tupu', '人物', '关系', '图谱'],
        group: 'reader',
        run: () => pane.toggleGraph(),
      },
      {
        id: 'reader.ask',
        title: t('commandPalette.toggleAsk'),
        subtitle: paneTitle,
        keywords: ['ask', 'ai', 'rag', 'wenshu', '问书', '防剧透'],
        group: 'reader',
        run: () => pane.openAsk(),
      },
      {
        id: 'reader.recap',
        title: t('commandPalette.triggerRecap'),
        subtitle: paneTitle,
        keywords: ['recap', 'summary', 'qianqing', '前情提要', '回顾'],
        group: 'reader',
        run: () => pane.triggerRecap(),
      },
      {
        id: 'reader.theme.cycle',
        title: t('commandPalette.cycleReaderTheme'),
        subtitle: settings.readerTheme,
        keywords: ['paper', 'theme', 'sepia', 'dark', 'ink', 'zhizhang', '纸张', '主题', '护眼', '夜间'],
        group: 'reader',
        run: () => pane.cycleTheme(),
      },
      {
        id: 'reader.flow.toggle',
        title: t('commandPalette.toggleFlow'),
        subtitle: settings.readingFlow === 'scrolled' ? 'scrolled → paginated' : 'paginated → scrolled',
        keywords: ['flow', 'scroll', 'paginated', 'gundong', '滚动', '分页'],
        group: 'reader',
        run: () => {
          settings.readingFlow = settings.readingFlow === 'scrolled' ? 'paginated' : 'scrolled'
        },
      },
      {
        id: 'reader.columns.toggle',
        title: t('commandPalette.toggleColumns'),
        subtitle: settings.columnMode,
        keywords: ['column', 'single', 'double', 'fenlan', '单栏', '双栏'],
        group: 'reader',
        run: () => {
          settings.columnMode = settings.columnMode === 'single' ? 'double' : 'single'
        },
      },
    )

    // 目录章节（@ 前缀直达）
    const tocList = pane.getToc()
    tocList.forEach((entry, idx) => {
      items.push({
        id: `toc:${activePane.value}:${idx}`,
        title: entry.label,
        subtitle: paneTitle,
        group: 'toc',
        run: () => { void pane.jumpTo(entry.target) },
      })
    })
  }

  if (canSplit.value) {
    items.push({
      id: 'reader.split.toggle',
      title: hasRightBook.value ? t('commandPalette.splitClose') : t('commandPalette.splitToggle'),
      keywords: ['split', 'dual', 'side', 'fenping', '分屏', '对照'],
      shortcut: 'Ctrl+\\',
      group: 'reader',
      run: () => toggleSplit(),
    })
    if (hasRightBook.value) {
      items.push(
        {
          id: 'reader.split.swap',
          title: t('commandPalette.splitSwap'),
          keywords: ['swap', 'split', 'jiaohuan', '交换', '分屏'],
          shortcut: 'Ctrl+Shift+X',
          group: 'reader',
          run: () => swapSplitPanes(),
        },
        {
          id: 'reader.split.focusLeft',
          title: t('commandPalette.splitFocusLeft'),
          shortcut: 'Alt+1',
          group: 'reader',
          run: () => focusPane('left'),
        },
        {
          id: 'reader.split.focusRight',
          title: t('commandPalette.splitFocusRight'),
          shortcut: 'Alt+2',
          group: 'reader',
          run: () => focusPane('right'),
        },
        {
          id: 'reader.split.ratio50',
          title: t('commandPalette.splitRatio50'),
          keywords: ['ratio', '50', 'split', 'bili', '比例', '分屏'],
          group: 'reader',
          run: () => setSplitRatio(0.5),
        },
        {
          id: 'reader.split.ratio60',
          title: t('commandPalette.splitRatio60'),
          keywords: ['ratio', '60', 'split', 'bili', '比例', '分屏'],
          group: 'reader',
          run: () => setSplitRatio(0.6),
        },
      )
    }
  }

  return items
})

onMounted(() => {
  window.addEventListener('keydown', onWorkspaceKeydown)
  setPaletteCloseFocusRestore(() => activePaneInstance()?.focusReadingArea())
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWorkspaceKeydown)
  setPaletteCloseFocusRestore(null)
})
</script>

<template>
  <div
    ref="workspaceRef"
    data-testid="reader-workspace"
    :data-split="isSplitActive ? 'true' : 'false'"
    class="relative flex h-full w-full overflow-hidden bg-[var(--reader-paper)]"
    :class="dragging ? 'select-none cursor-col-resize' : ''"
  >
    <!-- 主栏（左栏） -->
    <div
      class="relative min-h-0 min-w-0"
      :class="isSplitActive ? 'shrink-0' : 'flex-1'"
      :style="isSplitActive ? { width: `${splitRatio * 100}%` } : undefined"
    >
      <ReaderPane
        ref="leftPaneRef"
        :key="`left:${primaryBookId}`"
        :book-id="primaryBookId"
        pane-id="left"
        :is-split="isSplitActive"
        :is-active="!isSplitActive || activePane === 'left'"
        :can-split="canSplit"
        :show-window-controls="!isSplitActive"
        @activate="activePane = 'left'"
        @toggle-split="toggleSplit"
        @swap-split="swapSplitPanes"
        @close-split="closeSplit"
        @focus-pane="focusPane"
        @tts-started="rightPaneRef?.stopTts()"
      />
    </div>

    <!-- 可拖拽分隔条 -->
    <div
      v-show="isSplitActive"
      data-testid="split-resizer"
      role="separator"
      aria-orientation="vertical"
      :aria-valuenow="Math.round(splitRatio * 100)"
      class="group relative z-20 flex w-1.5 shrink-0 cursor-col-resize items-center justify-center bg-[var(--color-border-subtle)]/70 transition-colors hover:bg-[var(--color-accent)]/60"
      @pointerdown="onSplitterPointerDown"
      @dblclick="setSplitRatio(0.5)"
    >
      <span class="h-8 w-0.5 rounded-full bg-[var(--color-text-tertiary)]/50 group-hover:bg-[var(--color-accent)]" />
    </div>

    <!-- 副栏（右栏：真实书籍，窗口缩窄时用 v-show 隐藏以保护 ResizeObserver） -->
    <div
      v-if="splitBookId"
      v-show="!splitCollapsed"
      data-testid="reader-split-right"
      class="relative min-h-0 min-w-0 flex-1"
    >
      <ReaderPane
        ref="rightPaneRef"
        :key="`right:${splitBookId}`"
        :book-id="splitBookId"
        pane-id="right"
        :is-split="true"
        :is-active="activePane === 'right'"
        :can-split="canSplit"
        :show-window-controls="true"
        :read-only-progress="rightReadOnlyProgress"
        @activate="activePane = 'right'"
        @toggle-split="toggleSplit"
        @swap-split="swapSplitPanes"
        @close-split="closeSplit"
        @focus-pane="focusPane"
        @tts-started="leftPaneRef?.stopTts()"
      />
    </div>

    <!-- 副栏挑书面板（点击工具栏「分屏对照」但尚未选定右书时展示） -->
    <div
      v-else-if="splitPickerOpen && !splitCollapsed"
      data-testid="split-book-picker"
      class="flex min-h-0 min-w-0 flex-1 flex-col border-l border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-primary)]"
    >
      <div class="flex h-12 shrink-0 items-center justify-between border-b border-[var(--color-border-subtle)] px-4">
        <div class="flex items-center gap-2 text-sm font-semibold">
          <Columns2 class="h-4 w-4 text-[var(--color-accent)]" aria-hidden="true" />
          <span>{{ t('splitView.chooseBook') }}</span>
        </div>
        <button
          type="button"
          class="rounded-lg p-1.5 text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
          :aria-label="t('splitView.closeSplit')"
          @click="closeSplit"
        >
          <X class="h-4 w-4" aria-hidden="true" />
        </button>
      </div>

      <div class="border-b border-[var(--color-border-subtle)] p-4">
        <div class="flex items-center gap-2 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-3 py-2">
          <Search class="h-4 w-4 text-[var(--color-text-tertiary)]" aria-hidden="true" />
          <input
            v-model="pickerQuery"
            type="text"
            :placeholder="t('commandPalette.placeholder')"
            class="min-w-0 flex-1 bg-transparent text-sm focus:outline-none"
          />
        </div>
        <p class="mt-2 text-xs text-[var(--color-text-tertiary)]">
          {{ t('splitView.chooseBookHint') }}
          <button
            type="button"
            class="ml-1 font-medium text-[var(--color-accent)] hover:underline"
            @click="openCommandPalette('#')"
          >
            Ctrl+K
          </button>
        </p>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto p-3">
        <div v-if="pickerLoading" class="py-10 text-center text-sm text-[var(--color-text-tertiary)]">
          {{ t('commandPalette.loading') }}
        </div>
        <div v-else-if="filteredPickerBooks.length === 0" class="py-10 text-center text-sm text-[var(--color-text-tertiary)]">
          {{ t('commandPalette.empty') }}
        </div>
        <div v-else class="space-y-1">
          <button
            v-for="book in filteredPickerBooks"
            :key="book.id"
            type="button"
            class="flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left transition hover:bg-[var(--color-surface-raised)]"
            @click="openSplitBook(book.id)"
          >
            <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-[var(--color-surface-sunken)] text-[var(--color-text-secondary)]">
              <BookOpen class="h-4 w-4" aria-hidden="true" />
            </span>
            <div class="min-w-0 flex-1">
              <div class="truncate text-sm font-medium text-[var(--color-text-primary)]">
                {{ book.title || book.id }}
              </div>
              <div class="truncate text-xs text-[var(--color-text-tertiary)]">
                {{ book.author || (book.format || 'epub').toUpperCase() }}
              </div>
            </div>
            <span
              v-if="book.id === primaryBookId"
              class="shrink-0 rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[10px] text-[var(--color-text-tertiary)]"
            >
              {{ t('splitView.sameBookReadonly') }}
            </span>
          </button>
        </div>
      </div>
    </div>

    <!-- 拖拽时覆盖透明遮罩，防止 iframe 吞掉 pointermove/pointerup -->
    <div v-if="dragging" class="fixed inset-0 z-50 cursor-col-resize" />
  </div>
</template>
