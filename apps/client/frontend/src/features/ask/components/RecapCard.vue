<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { History, MessageSquareQuote, RefreshCw, Users, X } from 'lucide-vue-next'
import type { RecapStatus } from '../useRecap'

const props = defineProps<{
  visible: boolean
  status: RecapStatus
  text: string
  characters: string[]
  chapterCount: number
  errorText: string
  quotaMessage: string
  fromCache: boolean
  progressPct: number
}>()

const emit = defineEmits<{
  dismiss: []
  refresh: []
  openAsk: []
}>()

const { t } = useI18n()
</script>

<template>
  <Transition name="t-rise">
    <section
      v-if="props.visible"
      data-testid="recap-card"
      role="dialog"
      :aria-label="t('recap.title')"
      class="absolute bottom-4 left-1/2 z-30 w-[min(92vw,30rem)] -translate-x-1/2 rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 p-4 shadow-2xl backdrop-blur-md"
    >
      <!-- 头部 -->
      <div class="mb-2 flex items-center justify-between gap-2">
        <div class="flex items-center gap-2 text-xs font-semibold text-[var(--color-text-primary)]">
          <History aria-hidden="true" class="h-4 w-4 text-[var(--color-accent)]" />
          <span>{{ t('recap.title') }}</span>
          <span class="rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[10px] font-normal text-[var(--color-text-tertiary)] tabular-nums">
            {{ props.progressPct }}%
            <template v-if="props.chapterCount > 0">
              · {{ t('recap.recentChapters', { n: props.chapterCount }) }}
            </template>
          </span>
        </div>

        <div class="flex items-center gap-1">
          <button
            type="button"
            data-testid="recap-refresh"
            :disabled="props.status === 'streaming' || props.status === 'indexing'"
            class="rounded-lg p-1.5 text-[var(--color-text-tertiary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)] disabled:opacity-40"
            :title="t('recap.refresh')"
            @click="emit('refresh')"
          >
            <RefreshCw
              aria-hidden="true"
              class="h-3.5 w-3.5"
              :class="props.status === 'streaming' || props.status === 'indexing' ? 'animate-spin' : ''"
            />
          </button>
          <button
            type="button"
            data-testid="recap-close"
            class="rounded-lg p-1.5 text-[var(--color-text-tertiary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
            :aria-label="t('recap.dismiss')"
            @click="emit('dismiss')"
          >
            <X aria-hidden="true" class="h-4 w-4" />
          </button>
        </div>
      </div>

      <!-- 近期活跃人物 -->
      <div
        v-if="props.characters.length > 0"
        class="mb-2.5 flex flex-wrap items-center gap-1 text-[11px]"
      >
        <span class="flex items-center gap-1 text-[var(--color-text-tertiary)]">
          <Users aria-hidden="true" class="h-3 w-3" />
          {{ t('recap.activeCharacters') }}
        </span>
        <span
          v-for="name in props.characters"
          :key="name"
          class="rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[11px] font-medium text-[var(--color-text-secondary)]"
        >
          {{ name }}
        </span>
      </div>

      <!-- 正文区域 -->
      <div class="max-h-56 overflow-y-auto text-xs leading-relaxed text-[var(--color-text-primary)]">
        <p v-if="props.status === 'quota'" class="text-warning-fg">
          {{ props.quotaMessage }}
        </p>
        <p v-else-if="props.status === 'error'" class="text-danger-fg">
          {{ props.errorText === 'sign_in_required' ? t('ask.signInRequired') : props.errorText }}
        </p>
        <p
          v-else-if="props.status === 'indexing' && !props.text"
          class="py-3 text-[var(--color-text-tertiary)]"
        >
          {{ t('ask.indexing') }}
        </p>
        <p
          v-else-if="props.status === 'streaming' && !props.text"
          class="py-3 text-[var(--color-text-tertiary)]"
        >
          {{ t('recap.generating') }}
        </p>
        <div v-else class="whitespace-pre-wrap break-words">
          {{ props.text }}
          <span
            v-if="props.status === 'streaming'"
            class="ml-0.5 inline-block h-3 w-1.5 animate-pulse bg-current align-middle"
          />
        </div>
      </div>

      <!-- 底部操作 -->
      <div class="mt-3 flex items-center justify-between gap-2 border-t border-[var(--color-border-subtle)] pt-2.5 text-xs">
        <button
          type="button"
          data-testid="recap-open-ask"
          class="flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-accent)]"
          @click="emit('openAsk')"
        >
          <MessageSquareQuote aria-hidden="true" class="h-3.5 w-3.5" />
          <span>{{ t('recap.askMore') }}</span>
        </button>

        <button
          type="button"
          data-testid="recap-continue"
          class="rounded-lg bg-[var(--color-accent)] px-3 py-1 font-medium text-[var(--color-accent-contrast)] transition hover:opacity-90"
          @click="emit('dismiss')"
        >
          {{ t('recap.continueReading') }}
        </button>
      </div>
    </section>
  </Transition>
</template>
