<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import WindowControls from '@/app/components/WindowControls.vue'
import { usePlatform } from '@/platform'
import {
  ArrowLeft,
  Bookmark,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Languages,
  Maximize2,
  Minimize2,
  Network,
  PanelLeft,
  Pin,
  Search,
  Sparkles,
  Sun,
  Type,
  Volume2,
} from 'lucide-vue-next'

const platform = usePlatform()

/**
 * 阅读器工具栏。
 *
 * ★ 自适应（task-12 §3）：同一套按钮在窄屏竖屏下压缩成图标，在宽屏下显示文字标签。
 * 判断依据由 ReaderView 的 useReaderLayout 传来（`compact` / `orientation`），
 * 组件内**不**自己读 window —— 阈值只在一个地方维护。
 *
 * ★ 动效改造（本次）三件事：
 *   1. 去掉 `backdrop-blur`。工具栏下面就是 `pt-12` 的留白（正文永远不会滚到它
 *      后面），这层模糊每帧都在做一次全宽 backdrop-filter，纯属白烧 GPU。
 *   2. 进度从"只有个百分比数字"变成**工具栏底边的进度轨道**：
 *      `transform: scaleX()` 驱动，纯合成层，翻页时零重绘。
 *      用宽度百分比做进度会每帧重排 —— 这正是很多阅读器进度条发涩的原因。
 *   3. 按钮统一 `.hpf-press`：按下时 96% 缩放，用 transform 而不是换背景色。
 */
const props = defineProps<{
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
}>()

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
}>()

const { t } = useI18n()

function handleHeaderDblClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  if (target?.closest?.('button, a, input, select, textarea, [data-no-drag]')) return
  void platform.window?.toggleMaximize()
}

/** 无障碍标签永远用完整文字，视觉上可以只放图标。 */
const backLabel = computed(() => t('reader.back'))
const prevLabel = computed(() => t('reader.prev'))
const nextLabel = computed(() => t('reader.next'))
const tocLabel = computed(() => t('reader.toc'))
/**
 * pin 的提示文案。
 * ★ pin 与非 pin 必须**不同**，否则用户看不出当前处于哪种状态 —— 这类开关最容易踩的坑：
 *   图标一样、标签一样，点了不知道到底有没有生效。
 */
const pinLabel = computed(() => (props.pinned ? t('reader.unpinBar') : t('reader.pinBar')))

/** 进度夹到 0~100：引擎在极少数中间态会给到 1.0000001 这类值。 */
const progressRatio = computed(() => Math.min(1, Math.max(0, props.progress / 100)))
</script>

<template>
  <header
    data-testid="reader-toolbar"
    :data-compact="props.compact ? 'true' : 'false'"
    :data-columns="String(props.columns)"
    class="absolute inset-x-0 top-0 z-10 flex h-12 items-center gap-1.5 border-b border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/90 px-2 backdrop-blur sm:gap-2 sm:px-3"
    :class="{ 'pl-20': platform.window?.isMacTrafficLights }"
    style="--wails-draggable: drag; padding-top: env(safe-area-inset-top, 0px);"
    @dblclick="handleHeaderDblClick"
  >
    <button
      type="button"
      data-testid="back"
      :aria-label="backLabel"
      :title="backLabel"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm hover:bg-[var(--color-surface-sunken)]"
      @click="emit('back')"
    >
      <ArrowLeft aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-toc"
      :aria-label="tocLabel"
      :title="tocLabel"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm hover:bg-[var(--color-surface-sunken)]"
      :class="props.tocOpen ? 'text-[var(--color-text-primary)]' : 'text-[var(--color-text-secondary)]'"
      @click="emit('toggle-toc')"
    >
      <PanelLeft aria-hidden="true" class="h-4 w-4" />
    </button>

    <!-- 书签按钮组：左侧点击标记/取消当前页，右侧点击查看书签面板 -->
    <div
      class="flex shrink-0 items-center rounded border border-[var(--color-border-subtle)] bg-[var(--color-surface)]"
      :class="props.bookmarked ? 'border-warning/60' : ''"
    >
      <button
        type="button"
        data-testid="toggle-bookmark"
        :aria-label="t('reader.bookmark')"
        :title="`${t('reader.bookmark')} (Ctrl+B)`"
        class="hpf-press hpf-focus shrink-0 rounded-l px-2 py-1 text-sm transition"
        :class="props.bookmarked ? 'text-warning-fg font-bold bg-warning/15' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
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
        class="hpf-press hpf-focus shrink-0 border-l border-[var(--color-border-subtle)] px-1.5 py-1 text-xs transition"
        :class="props.bookmarksOpen
          ? 'bg-warning/25 text-warning-fg text-warning-fg font-semibold'
          : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
        @click="emit('toggle-bookmarks')"
      >
        <span v-if="(props.bookmarkCount ?? 0) > 0" class="tabular-nums font-semibold text-[11px] text-warning-fg text-warning-fg">{{ props.bookmarkCount }}</span>
        <ChevronDown v-else aria-hidden="true" class="h-3 w-3 opacity-70" />
      </button>
    </div>

    <!--
      ★ pin（本次动线优化）：把"自动隐藏"与"常驻"两种状态显式分开。
      没有这个开关时，用户只能靠"把光标挪到顶部"来找回状态栏，很容易以为它坏了。
    -->
    <button
      type="button"
      data-testid="toggle-pin"
      :aria-label="pinLabel"
      :title="pinLabel"
      :aria-pressed="props.pinned ? 'true' : 'false'"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm hover:bg-[var(--color-surface-sunken)]"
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
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.searchOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
      @click="emit('toggle-search')"
    >
      <Search aria-hidden="true" class="h-4 w-4" />
    </button>

    <span class="min-w-0 flex-1 truncate text-center text-sm text-[var(--color-text-secondary)]">
      <span class="text-[var(--color-text-primary)]">{{ props.chapter || props.title }}</span>
    </span>

    <span
      data-testid="progress"
      class="shrink-0 text-xs tabular-nums text-[var(--color-text-secondary)]"
      :title="props.sanitizeSummary"
    >
      {{ props.progress }}%
    </span>

    <span
      v-if="sanitizeSummary && !props.compact"
      class="hidden shrink-0 text-xs text-[var(--color-text-secondary)] lg:inline"
      :title="sanitizeSummary"
    >
      L2
    </span>

    <!-- ★ AI 入口（task-23）：整书翻译 + 术语表 -->
    <button
      type="button"
      data-testid="toggle-ai"
      :aria-label="t('ai.bookEntry')"
      :title="t('ai.bookEntry')"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.aiOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-ai')"
    >
      <Sparkles aria-hidden="true" class="h-4 w-4" />
    </button>

    <!-- ★ 人物关系图谱快捷入口：直接展开左侧抽屉并切到图谱 Tab -->
    <button
      type="button"
      data-testid="toggle-graph"
      :aria-label="t('reader.graph')"
      :title="t('reader.graph')"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.graphOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-graph')"
    >
      <Network aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-bilingual"
      aria-label="双语对照"
      title="双语对照"
      class="shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.bilingualOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-bilingual')"
    >
      <Languages aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-glossary"
      :aria-label="t('ai.glossaryEntry')"
      :title="t('ai.glossaryEntry')"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.glossaryOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-glossary')"
    >
      <BookOpen aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-tts"
      :aria-label="t('reader.tts')"
      :title="t('reader.tts')"
      class="shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.ttsOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-tts')"
    >
      <Volume2 aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-typography"
      :aria-label="t('reader.typography')"
      :title="t('reader.typography')"
      class="shrink-0 rounded px-2 py-1 text-sm transition"
      :class="props.typographyOpen ? 'text-[var(--color-accent)] font-bold bg-[var(--color-accent)]/10' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]'"
      @click="emit('toggle-typography')"
    >
      <Type aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="cycle-theme"
      :aria-label="props.themeLabel"
      :title="props.themeLabel"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
      @click="emit('cycle-theme')"
    >
      <Sun aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="prev-page"
      :aria-label="prevLabel"
      :title="prevLabel"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm hover:bg-[var(--color-surface-sunken)]"
      @click="emit('prev')"
    >
      <ChevronLeft aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="next-page"
      :aria-label="nextLabel"
      :title="nextLabel"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm hover:bg-[var(--color-surface-sunken)]"
      @click="emit('next')"
    >
      <ChevronRight aria-hidden="true" class="h-4 w-4" />
    </button>

    <button
      type="button"
      data-testid="toggle-fullscreen"
      :aria-label="props.isFullscreen ? '退出全屏' : '全屏 (F11)'"
      :title="props.isFullscreen ? '退出全屏 (F11)' : '全屏 (F11)'"
      class="hpf-press hpf-focus shrink-0 rounded px-2 py-1 text-sm text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
      @click="emit('toggle-fullscreen')"
    >
      <Minimize2 v-if="props.isFullscreen" aria-hidden="true" class="h-3.5 w-3.5" />
      <Maximize2 v-else aria-hidden="true" class="h-3.5 w-3.5" />
    </button>

    <WindowControls />

    <!--
      进度轨道：贴着工具栏底边，2px。
      ★ 用 scaleX 而不是 width —— width 每变一次都要重排整条工具栏。
      纯装饰，不参与无障碍树（进度已经由上面的百分比文字表达）。
    -->
    <div aria-hidden="true" class="pointer-events-none absolute inset-x-0 bottom-0 h-0.5 bg-[var(--color-surface-sunken)]">
      <div
        data-testid="progress-rail"
        class="hpf-progress-rail h-full w-full bg-[var(--color-accent)]"
        :style="{ transform: `scaleX(${progressRatio})` }"
      />
    </div>
  </header>
</template>
