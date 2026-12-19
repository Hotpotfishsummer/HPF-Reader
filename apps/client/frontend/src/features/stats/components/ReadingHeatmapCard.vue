<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock, Flame, CalendarDays, Trophy } from 'lucide-vue-next'
import {
  buildHeatmapCells,
  computeReadingSummary,
  formatDurationCompact,
  loadReadingStats,
  useReadingStatsVersion,
} from '../readingStatsStore'

const { t } = useI18n()
const version = useReadingStatsVersion()

const stats = computed(() => {
  void version.value
  return loadReadingStats()
})

const summary = computed(() => computeReadingSummary(stats.value))
const cells = computed(() => buildHeatmapCells(stats.value, 16))

function cellClass(level: 0 | 1 | 2 | 3 | 4): string {
  switch (level) {
    case 0:
      return 'bg-[var(--color-surface-sunken)]'
    case 1:
      return 'bg-[var(--color-accent)]/25'
    case 2:
      return 'bg-[var(--color-accent)]/50'
    case 3:
      return 'bg-[var(--color-accent)]/75'
    case 4:
      return 'bg-[var(--color-accent)]'
  }
}
</script>

<template>
  <section
    data-testid="reading-heatmap-card"
    class="rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-5 shadow-sm"
  >
    <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
      <div>
        <h2 class="text-base font-semibold text-[var(--color-text-primary)]">
          {{ t('stats.title') }}
        </h2>
        <p class="mt-0.5 text-xs text-[var(--color-text-secondary)]">
          {{ t('stats.subtitle') }}
        </p>
      </div>
      <div class="flex items-center gap-1.5 text-[11px] text-[var(--color-text-tertiary)]">
        <span>{{ t('stats.less') }}</span>
        <span class="h-2.5 w-2.5 rounded-sm bg-[var(--color-surface-sunken)]" />
        <span class="h-2.5 w-2.5 rounded-sm bg-[var(--color-accent)]/25" />
        <span class="h-2.5 w-2.5 rounded-sm bg-[var(--color-accent)]/50" />
        <span class="h-2.5 w-2.5 rounded-sm bg-[var(--color-accent)]/75" />
        <span class="h-2.5 w-2.5 rounded-sm bg-[var(--color-accent)]" />
        <span>{{ t('stats.more') }}</span>
      </div>
    </div>

    <!-- 关键指标卡片 -->
    <div class="mb-4 grid grid-cols-2 gap-3 sm:grid-cols-4">
      <div class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-3">
        <div class="flex items-center gap-1.5 text-xs text-[var(--color-text-secondary)]">
          <Clock class="h-3.5 w-3.5 text-[var(--color-accent)]" aria-hidden="true" />
          <span>{{ t('stats.today') }}</span>
        </div>
        <div class="mt-1 text-lg font-semibold tabular-nums text-[var(--color-text-primary)]">
          {{ formatDurationCompact(summary.todaySeconds) }}
        </div>
      </div>

      <div class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-3">
        <div class="flex items-center gap-1.5 text-xs text-[var(--color-text-secondary)]">
          <CalendarDays class="h-3.5 w-3.5 text-[var(--color-accent)]" aria-hidden="true" />
          <span>{{ t('stats.last7Days') }}</span>
        </div>
        <div class="mt-1 text-lg font-semibold tabular-nums text-[var(--color-text-primary)]">
          {{ formatDurationCompact(summary.weekSeconds) }}
        </div>
      </div>

      <div class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-3">
        <div class="flex items-center gap-1.5 text-xs text-[var(--color-text-secondary)]">
          <Flame class="h-3.5 w-3.5 text-warning-fg" aria-hidden="true" />
          <span>{{ t('stats.streak') }}</span>
        </div>
        <div class="mt-1 text-lg font-semibold tabular-nums text-[var(--color-text-primary)]">
          {{ t('stats.days', { n: summary.streakDays }) }}
        </div>
      </div>

      <div class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-3">
        <div class="flex items-center gap-1.5 text-xs text-[var(--color-text-secondary)]">
          <Trophy class="h-3.5 w-3.5 text-success-fg" aria-hidden="true" />
          <span>{{ t('stats.total') }}</span>
        </div>
        <div class="mt-1 text-lg font-semibold tabular-nums text-[var(--color-text-primary)]">
          {{ formatDurationCompact(summary.totalSeconds) }}
        </div>
      </div>
    </div>

    <!-- 16 周 GitHub 风格热力图 -->
    <div class="overflow-x-auto pb-1">
      <div
        class="grid grid-flow-col grid-rows-7 gap-1"
        style="width: max-content"
      >
        <div
          v-for="cell in cells"
          :key="cell.date"
          class="h-3 w-3 rounded-[3px] transition-transform hover:scale-125"
          :class="cellClass(cell.level)"
          :title="`${cell.date}: ${formatDurationCompact(cell.seconds)}`"
        />
      </div>
    </div>
  </section>
</template>
