<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ChevronLeft,
  ChevronRight,
  Network,
  PanelLeft,
  Sparkles,
  Sun,
  Type,
  Volume2,
} from 'lucide-vue-next'

/**
 * 窄屏 / 触屏阅读器底部操作栏（Bottom Dock）。
 *
 * 设计要点：
 * - 单手拇指优先：所有按钮最小触控热区 ≥ 44×48px，底部自动适配 safe-area-inset-bottom。
 * - 上层为翻页与进度展示，下层为高频 6 大入口（目录 / 图谱 / AI / 朗读 / 主题 / 排版）。
 */
const props = defineProps<{
  progress: number
  chapter: string
  tocOpen: boolean
  graphOpen?: boolean
  aiOpen?: boolean
  ttsOpen?: boolean
  typographyOpen?: boolean
  themeLabel: string
}>()

const emit = defineEmits<{
  prev: []
  next: []
  'toggle-toc': []
  'toggle-graph': []
  'toggle-ai': []
  'toggle-tts': []
  'cycle-theme': []
  'toggle-typography': []
}>()

const { t } = useI18n()

const progressRatio = computed(() => Math.min(1, Math.max(0, props.progress / 100)))
</script>

<template>
  <nav
    data-testid="reader-bottom-bar"
    aria-label="Reader quick controls"
    class="absolute inset-x-0 bottom-0 z-10 border-t border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 shadow-[0_-4px_16px_rgba(0,0,0,0.06)] backdrop-blur-sm"
    style="padding-bottom: env(safe-area-inset-bottom, 0px);"
  >
    <!-- 上层：翻页大按钮 + 阅读进度轨道 -->
    <div class="flex items-center gap-2 border-b border-[var(--color-border-subtle)]/60 px-2 py-1">
      <button
        type="button"
        data-testid="bottom-prev-page"
        :aria-label="t('reader.prev')"
        class="hpf-press hpf-focus flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]"
        @click="emit('prev')"
      >
        <ChevronLeft aria-hidden="true" class="h-5 w-5" />
      </button>

      <div class="min-w-0 flex-1 px-1">
        <div class="mb-1.5 flex items-center justify-between gap-2 text-xs">
          <span class="truncate text-[var(--color-text-secondary)]">{{ props.chapter }}</span>
          <span class="shrink-0 font-medium tabular-nums text-[var(--color-text-primary)]">
            {{ props.progress }}%
          </span>
        </div>
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-[var(--color-surface-sunken)]">
          <div
            class="h-full w-full origin-left rounded-full bg-[var(--color-accent)] transition-transform duration-150"
            :style="{ transform: `scaleX(${progressRatio})` }"
          />
        </div>
      </div>

      <button
        type="button"
        data-testid="bottom-next-page"
        :aria-label="t('reader.next')"
        class="hpf-press hpf-focus flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]"
        @click="emit('next')"
      >
        <ChevronRight aria-hidden="true" class="h-5 w-5" />
      </button>
    </div>

    <!-- 下层：6 大高频触控入口 -->
    <div class="grid grid-cols-6 gap-0.5 px-1.5 py-1">
      <button
        type="button"
        data-testid="bottom-toggle-toc"
        :aria-label="t('reader.toc')"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] transition"
        :class="
          props.tocOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-toc')"
      >
        <PanelLeft aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">{{ t('reader.toc') }}</span>
      </button>

      <button
        type="button"
        data-testid="bottom-toggle-graph"
        :aria-label="t('reader.graph')"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] transition"
        :class="
          props.graphOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-graph')"
      >
        <Network aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">{{ t('reader.graph') }}</span>
      </button>

      <button
        type="button"
        data-testid="bottom-toggle-ai"
        :aria-label="t('ai.bookEntry')"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] transition"
        :class="
          props.aiOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-ai')"
      >
        <Sparkles aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">AI</span>
      </button>

      <button
        type="button"
        data-testid="bottom-toggle-tts"
        :aria-label="t('reader.tts')"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] transition"
        :class="
          props.ttsOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-tts')"
      >
        <Volume2 aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">{{ t('reader.tts') }}</span>
      </button>

      <button
        type="button"
        data-testid="bottom-cycle-theme"
        :aria-label="props.themeLabel"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] text-[var(--color-text-secondary)] transition active:bg-[var(--color-surface-sunken)]"
        @click="emit('cycle-theme')"
      >
        <Sun aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">{{ props.themeLabel }}</span>
      </button>

      <button
        type="button"
        data-testid="bottom-toggle-typography"
        :aria-label="t('reader.typography')"
        class="hpf-press hpf-focus flex min-h-[48px] flex-col items-center justify-center gap-0.5 rounded-xl px-1 text-[11px] transition"
        :class="
          props.typographyOpen
            ? 'bg-[var(--color-accent)]/12 font-semibold text-[var(--color-accent)]'
            : 'text-[var(--color-text-secondary)] active:bg-[var(--color-surface-sunken)]'
        "
        @click="emit('toggle-typography')"
      >
        <Type aria-hidden="true" class="h-[18px] w-[18px]" />
        <span class="truncate">{{ t('reader.typography') }}</span>
      </button>
    </div>
  </nav>
</template>
