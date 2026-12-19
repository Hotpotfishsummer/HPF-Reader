<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import WindowControls from '@/app/components/WindowControls.vue'
import { usePlatform } from '@/platform'
import {
  ArrowLeft,
  ArrowLeftRight,
  Bookmark,
  BookOpen,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Columns2,
  Command,
  Languages,
  Maximize2,
  Minimize2,
  MoreHorizontal,
  Network,
  PanelLeft,
  Pin,
  Search,
  Sparkles,
  Sun,
  Type,
  Volume2,
  X,
} from 'lucide-vue-next'

const platform = usePlatform()

/**
 * 阅读器顶部工具栏。
 *
 * 适配策略：
 * - 宽屏桌面态（compact === false）：清晰分组（导航/书签搜索 · 标题进度 · AI/图谱/阅读外观 · 翻页/窗口），
 *   按钮统一 34×34px 圆角热区，在触屏设备上（@media pointer: coarse）自动放大至 44×44px。
 * - 窄屏 / 触屏竖屏态（compact === true）：精简为「返回 · 标题 · 搜索 · 书签 · 更多(⋯)」，
 *   其余高频入口交由底部 ReaderBottomBar 单手触达，杜绝横向溢出与误触。
 */
const props = withDefaults(
  defineProps<{
    chapter: string
    progress: number
    tocOpen: boolean
    sanitizeSummary: string
    compact: boolean
    orientation: 'portrait' | 'landscape'
    columns: 1 | 2
    themeLabel: string
    title: string
    bookmarked?: boolean
    bookmarksOpen?: boolean
    bookmarkCount?: number
    searchOpen?: boolean
    bilingualOpen?: boolean
    ttsOpen?: boolean
    typographyOpen?: boolean
    aiOpen?: boolean
    glossaryOpen?: boolean
    graphOpen?: boolean
    isFullscreen?: boolean
    /** 顶部状态栏是否常驻（pin）：true 时不再自动收起，按钮也显示"取消固定"。 */
    pinned: boolean
    /** 是否显示原生窗口控制按钮（分屏左侧栏隐藏，避免重复关闭按钮）。 */
    showWindowControls?: boolean
    /** 宽屏桌面下允许开启分屏。 */
    canSplit?: boolean
    /** 当前是否处于分屏状态。 */
    isSplit?: boolean
    /** 分屏时标识当前栏位。 */
    paneId?: 'left' | 'right'
    /** 同书对照副栏的只读进度标识。 */
    readOnlyProgress?: boolean
  }>(),
  {
    showWindowControls: true,
    canSplit: false,
    isSplit: false,
    paneId: 'left',
    readOnlyProgress: false,
  },
)

const emit = defineEmits<{
  back: []
  prev: []
  next: []
  'toggle-toc': []
  'cycle-theme': []
  'toggle-ai': []
  'toggle-glossary': []
  'toggle-graph': []
  'toggle-typography': []
  'toggle-bilingual': []
  'toggle-tts': []
  'toggle-search': []
  'toggle-bookmark': []
  'toggle-bookmarks': []
  'toggle-fullscreen': []
  'toggle-pin': []
  'toggle-split': []
  'swap-split': []
  'close-split': []
  'open-palette': []
}>()

const { t } = useI18n()

const moreMenuOpen = ref(false)
const moreMenuRef = ref<HTMLElement | null>(null)

function handleDocPointerDown(event: PointerEvent): void {
  if (!moreMenuOpen.value) return
  const target = event.target as Node | null
  if (target && moreMenuRef.value?.contains(target)) return
  moreMenuOpen.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', handleDocPointerDown)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', handleDocPointerDown)
})

function handleHeaderDblClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  if (target?.closest?.('button, a, input, select, textarea, [data-no-drag]')) return
  void platform.window?.toggleMaximize()
}

function triggerFromMore(fn: () => void): void {
  moreMenuOpen.value = false
  fn()
}

/** 无障碍标签永远用完整文字，视觉上可以只放图标。 */
const backLabel = computed(() => t('reader.back'))
const prevLabel = computed(() => t('reader.prev'))
const nextLabel = computed(() => t('reader.next'))
const tocLabel = computed(() => t('reader.toc'))
const pinLabel = computed(() => (props.pinned ? t('reader.unpinBar') : t('reader.pinBar')))

/** 进度夹到 0~100：引擎在极少数中间态会给到 1.0000001 这类值。 */
const progressRatio = computed(() => Math.min(1, Math.max(0, props.progress / 100)))

const hasActiveMoreItem = computed(
  () =>
    Boolean(props.bilingualOpen) ||
    Boolean(props.glossaryOpen) ||
    Boolean(props.bookmarksOpen) ||
    Boolean(props.pinned) ||
    Boolean(props.isFullscreen),
)
</script>

<template>
  <header
    data-testid="reader-toolbar"
    :data-compact="props.compact ? 'true' : 'false'"
    :data-columns="String(props.columns)"
    class="absolute inset-x-0 top-0 z-10 flex min-h-12 items-center gap-1 border-b border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-2 backdrop-blur-sm sm:gap-1.5 sm:px-3"
    :class="{ 'pl-20': platform.window?.isMacTrafficLights }"
    style="--wails-draggable: drag; padding-top: env(safe-area-inset-top, 0px);"
    @dblclick="handleHeaderDblClick"
  >
    <!-- 左侧导航组 -->
    <button
      type="button"
      data-testid="back"
      :aria-label="backLabel"
      :title="backLabel"
      class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
      @click="emit('back')"
    >
      <ArrowLeft aria-hidden="true" class="h-4 w-4" />
    </button>

    <!-- 宽屏态：目录、书签组、图钉、搜索 -->
    <template v-if="!props.compact">
      <button
        type="button"
        data-testid="toggle-toc"
        :aria-label="tocLabel"
        :title="tocLabel"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.tocOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-toc')"
      >
        <PanelLeft aria-hidden="true" class="h-4 w-4" />
      </button>

      <!-- 书签按钮组：左侧点击标记/取消当前页，右侧点击查看书签面板 -->
      <div
        class="flex shrink-0 items-center rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)]"
        :class="props.bookmarked ? 'border-warning/60' : ''"
      >
        <button
          type="button"
          data-testid="toggle-bookmark"
          :aria-label="t('reader.bookmark')"
          :title="`${t('reader.bookmark')} (Ctrl+B)`"
          class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-l-lg transition"
          :class="
            props.bookmarked
              ? 'bg-warning/15 font-bold text-warning-fg'
              : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'
          "
          @click="emit('toggle-bookmark')"
        >
          <Bookmark
            aria-hidden="true"
            class="h-4 w-4"
            :fill="props.bookmarked ? 'currentColor' : 'none'"
          />
        </button>

        <button
          type="button"
          data-testid="open-bookmarks-panel"
          :aria-label="t('reader.bookmarksView') || '查看书签'"
          :title="`${t('reader.bookmarksView') || '查看书签'} (${props.bookmarkCount ?? 0})`"
          class="hpf-press hpf-focus flex min-h-[34px] shrink-0 items-center justify-center rounded-r-lg border-l border-[var(--color-border-subtle)] px-2 text-xs transition"
          :class="
            props.bookmarksOpen
              ? 'bg-warning/25 font-semibold text-warning-fg'
              : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'
          "
          @click="emit('toggle-bookmarks')"
        >
          <span
            v-if="(props.bookmarkCount ?? 0) > 0"
            class="text-[11px] font-semibold tabular-nums text-warning-fg"
          >
            {{ props.bookmarkCount }}
          </span>
          <ChevronDown v-else aria-hidden="true" class="h-3.5 w-3.5 opacity-70" />
        </button>
      </div>

      <button
        type="button"
        data-testid="toggle-pin"
        :aria-label="pinLabel"
        :title="pinLabel"
        :aria-pressed="props.pinned ? 'true' : 'false'"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg hover:bg-[var(--color-surface-sunken)]"
        :class="props.pinned ? 'text-[var(--color-accent)]' : 'text-[var(--color-text-secondary)]'"
        @click="emit('toggle-pin')"
      >
        <Pin
          aria-hidden="true"
          class="h-4 w-4"
          :fill="props.pinned ? 'currentColor' : 'none'"
        />
      </button>

      <button
        type="button"
        data-testid="toggle-search"
        :aria-label="t('reader.search')"
        :title="`${t('reader.search')} (Ctrl+F)`"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.searchOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-search')"
      >
        <Search aria-hidden="true" class="h-4 w-4" />
      </button>
    </template>

    <!-- 中间：章节名 -->
    <span class="min-w-0 flex-1 truncate px-1 text-center text-sm font-medium text-[var(--color-text-primary)]">
      {{ props.chapter || props.title }}
    </span>

    <!-- 宽屏态：进度 + AI/图谱组 + 阅读外观组 + 翻页/全屏/窗口控制 -->
    <template v-if="!props.compact">
      <span
        data-testid="progress"
        class="shrink-0 rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-xs font-medium tabular-nums text-[var(--color-text-secondary)]"
        :title="props.sanitizeSummary"
      >
        {{ props.progress }}%
      </span>

      <span aria-hidden="true" class="mx-0.5 hidden h-4 w-px shrink-0 bg-[var(--color-border-subtle)] md:inline-block" />

      <!-- AI 与知识辅助组 -->
      <button
        type="button"
        data-testid="toggle-ai"
        :aria-label="t('ai.bookEntry')"
        :title="t('ai.bookEntry')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.aiOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-ai')"
      >
        <Sparkles aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="toggle-graph"
        :aria-label="t('reader.graph')"
        :title="t('reader.graph')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.graphOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-graph')"
      >
        <Network aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="toggle-bilingual"
        :aria-label="t('reader.bilingual')"
        :title="t('reader.bilingual')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.bilingualOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-bilingual')"
      >
        <Languages aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="toggle-glossary"
        :aria-label="t('ai.glossaryEntry')"
        :title="t('ai.glossaryEntry')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.glossaryOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-glossary')"
      >
        <BookOpen aria-hidden="true" class="h-4 w-4" />
      </button>

      <span aria-hidden="true" class="mx-0.5 hidden h-4 w-px shrink-0 bg-[var(--color-border-subtle)] md:inline-block" />

      <!-- 朗读与排版外观组 -->
      <button
        type="button"
        data-testid="toggle-tts"
        :aria-label="t('reader.tts')"
        :title="t('reader.tts')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.ttsOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-tts')"
      >
        <Volume2 aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="toggle-typography"
        :aria-label="t('reader.typography')"
        :title="t('reader.typography')"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg transition"
        :class="
          props.typographyOpen
            ? 'bg-[var(--color-accent)]/12 font-bold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'
        "
        @click="emit('toggle-typography')"
      >
        <Type aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="cycle-theme"
        :aria-label="props.themeLabel"
        :title="props.themeLabel"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('cycle-theme')"
      >
        <Sun aria-hidden="true" class="h-4 w-4" />
      </button>

      <span aria-hidden="true" class="mx-0.5 hidden h-4 w-px shrink-0 bg-[var(--color-border-subtle)] md:inline-block" />

      <!-- 翻页与全屏 -->
      <button
        type="button"
        data-testid="prev-page"
        :aria-label="prevLabel"
        :title="prevLabel"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('prev')"
      >
        <ChevronLeft aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        type="button"
        data-testid="next-page"
        :aria-label="nextLabel"
        :title="nextLabel"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('next')"
      >
        <ChevronRight aria-hidden="true" class="h-4 w-4" />
      </button>

      <!-- 命令面板与分屏对照（桌面宽屏） -->
      <button
        type="button"
        data-testid="toolbar-command-palette"
        :aria-label="`${t('commandPalette.title')} (Ctrl+K)`"
        :title="`${t('commandPalette.title')} (Ctrl+K)`"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('open-palette')"
      >
        <Command aria-hidden="true" class="h-3.5 w-3.5" />
      </button>

      <button
        v-if="props.canSplit && !props.isSplit"
        type="button"
        data-testid="toggle-split-view"
        :aria-label="`${t('splitView.openSplit')} (Ctrl+\\)`"
        :title="`${t('splitView.openSplit')} (Ctrl+\\)`"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('toggle-split')"
      >
        <Columns2 aria-hidden="true" class="h-4 w-4" />
      </button>

      <button
        v-if="props.isSplit && props.paneId === 'right'"
        type="button"
        data-testid="swap-split-panes"
        :aria-label="`${t('splitView.swapPanes')} (Ctrl+Shift+X)`"
        :title="`${t('splitView.swapPanes')} (Ctrl+Shift+X)`"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('swap-split')"
      >
        <ArrowLeftRight aria-hidden="true" class="h-3.5 w-3.5" />
      </button>

      <button
        v-if="props.isSplit && props.paneId === 'right'"
        type="button"
        data-testid="close-split-pane"
        :aria-label="`${t('splitView.closeSplit')} (Ctrl+\\)`"
        :title="`${t('splitView.closeSplit')} (Ctrl+\\)`"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-danger/10 hover:text-danger-fg"
        @click="emit('close-split')"
      >
        <X aria-hidden="true" class="h-4 w-4" />
      </button>

      <span
        v-if="props.readOnlyProgress"
        data-testid="split-readonly-badge"
        class="hidden shrink-0 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[10px] font-medium text-[var(--color-text-tertiary)] xl:inline"
        :title="t('splitView.sameBookReadonly')"
      >
        {{ t('splitView.sameBookReadonly') }}
      </span>

      <button
        v-if="props.showWindowControls !== false"
        type="button"
        data-testid="toggle-fullscreen"
        :aria-label="props.isFullscreen ? '退出全屏' : '全屏 (F11)'"
        :title="props.isFullscreen ? '退出全屏 (F11)' : '全屏 (F11)'"
        class="reader-tb-btn hpf-press hpf-focus shrink-0 rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
        @click="emit('toggle-fullscreen')"
      >
        <Minimize2 v-if="props.isFullscreen" aria-hidden="true" class="h-3.5 w-3.5" />
        <Maximize2 v-else aria-hidden="true" class="h-3.5 w-3.5" />
      </button>

      <WindowControls v-if="props.showWindowControls !== false" />
    </template>

    <!-- 窄屏 / 触屏紧凑态右侧：仅保留 搜索 · 书签 · 更多(⋯)，确保 44px 热区且零溢出 -->
    <template v-else>
      <button
        type="button"
        data-testid="toggle-search"
        :aria-label="t('reader.search')"
        class="reader-tb-btn reader-tb-btn-touch hpf-press hpf-focus shrink-0 rounded-xl transition"
        :class="
          props.searchOpen
            ? 'bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-search')"
      >
        <Search aria-hidden="true" class="h-[18px] w-[18px]" />
      </button>

      <button
        type="button"
        data-testid="toggle-bookmark"
        :aria-label="t('reader.bookmark')"
        class="reader-tb-btn reader-tb-btn-touch hpf-press hpf-focus shrink-0 rounded-xl transition"
        :class="
          props.bookmarked
            ? 'bg-warning/15 text-warning-fg'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-bookmark')"
      >
        <Bookmark
          aria-hidden="true"
          class="h-[18px] w-[18px]"
          :fill="props.bookmarked ? 'currentColor' : 'none'"
        />
      </button>

      <div ref="moreMenuRef" class="relative shrink-0">
        <button
          type="button"
          data-testid="toolbar-more"
          :aria-label="t('reader.moreTools')"
          :aria-expanded="moreMenuOpen ? 'true' : 'false'"
          class="reader-tb-btn reader-tb-btn-touch hpf-press hpf-focus rounded-xl transition"
          :class="
            moreMenuOpen || hasActiveMoreItem
              ? 'bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
              : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
          "
          @click="moreMenuOpen = !moreMenuOpen"
        >
          <MoreHorizontal aria-hidden="true" class="h-5 w-5" />
        </button>

        <div
          v-if="moreMenuOpen"
          data-testid="toolbar-more-menu"
          class="absolute right-0 top-full z-30 mt-1.5 w-48 overflow-hidden rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] py-1.5 text-sm shadow-xl"
        >
          <button
            type="button"
            class="flex min-h-[44px] w-full items-center gap-3 px-3.5 text-left transition hover:bg-[var(--color-surface-sunken)]"
            :class="props.bookmarksOpen ? 'font-semibold text-warning-fg' : 'text-[var(--color-text-primary)]'"
            @click="triggerFromMore(() => emit('toggle-bookmarks'))"
          >
            <Bookmark aria-hidden="true" class="h-4 w-4 shrink-0" />
            <span class="flex-1 truncate">{{ t('reader.bookmarksView') || t('reader.bookmark') }}</span>
            <span v-if="(props.bookmarkCount ?? 0) > 0" class="text-xs tabular-nums text-[var(--color-text-tertiary)]">
              {{ props.bookmarkCount }}
            </span>
          </button>

          <button
            type="button"
            class="flex min-h-[44px] w-full items-center gap-3 px-3.5 text-left transition hover:bg-[var(--color-surface-sunken)]"
            :class="props.bilingualOpen ? 'font-semibold text-[var(--color-accent)]' : 'text-[var(--color-text-primary)]'"
            @click="triggerFromMore(() => emit('toggle-bilingual'))"
          >
            <Languages aria-hidden="true" class="h-4 w-4 shrink-0" />
            <span class="truncate">{{ t('reader.bilingual') }}</span>
          </button>

          <button
            type="button"
            class="flex min-h-[44px] w-full items-center gap-3 px-3.5 text-left transition hover:bg-[var(--color-surface-sunken)]"
            :class="props.glossaryOpen ? 'font-semibold text-[var(--color-accent)]' : 'text-[var(--color-text-primary)]'"
            @click="triggerFromMore(() => emit('toggle-glossary'))"
          >
            <BookOpen aria-hidden="true" class="h-4 w-4 shrink-0" />
            <span class="truncate">{{ t('ai.glossaryEntry') }}</span>
          </button>

          <div class="my-1 border-t border-[var(--color-border-subtle)]/70" />

          <button
            type="button"
            class="flex min-h-[44px] w-full items-center gap-3 px-3.5 text-left transition hover:bg-[var(--color-surface-sunken)]"
            :class="props.pinned ? 'font-semibold text-[var(--color-accent)]' : 'text-[var(--color-text-primary)]'"
            @click="triggerFromMore(() => emit('toggle-pin'))"
          >
            <Pin aria-hidden="true" class="h-4 w-4 shrink-0" :fill="props.pinned ? 'currentColor' : 'none'" />
            <span class="truncate">{{ pinLabel }}</span>
          </button>

          <button
            type="button"
            class="flex min-h-[44px] w-full items-center gap-3 px-3.5 text-left transition hover:bg-[var(--color-surface-sunken)]"
            :class="props.isFullscreen ? 'font-semibold text-[var(--color-accent)]' : 'text-[var(--color-text-primary)]'"
            @click="triggerFromMore(() => emit('toggle-fullscreen'))"
          >
            <Minimize2 v-if="props.isFullscreen" aria-hidden="true" class="h-4 w-4 shrink-0" />
            <Maximize2 v-else aria-hidden="true" class="h-4 w-4 shrink-0" />
            <span class="truncate">{{ props.isFullscreen ? '退出全屏' : '全屏' }}</span>
          </button>
        </div>
      </div>
    </template>

    <!-- 进度轨道：贴着工具栏底边，2px，使用 scaleX 纯合成层 -->
    <div aria-hidden="true" class="pointer-events-none absolute inset-x-0 bottom-0 h-0.5 bg-[var(--color-surface-sunken)]">
      <div
        data-testid="progress-rail"
        class="hpf-progress-rail h-full w-full bg-[var(--color-accent)]"
        :style="{ transform: `scaleX(${progressRatio})` }"
      />
    </div>
  </header>
</template>

<style scoped>
.reader-tb-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 34px;
  min-height: 34px;
  padding: 0 6px;
}

.reader-tb-btn-touch {
  min-width: 44px;
  min-height: 44px;
}

/* 触屏设备（即使在横屏平板上）也强制 44×44px 触控热区 */
@media (pointer: coarse) {
  .reader-tb-btn {
    min-width: 44px;
    min-height: 44px;
  }
}
</style>
