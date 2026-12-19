<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  BookOpen,
  History,
  Send,
  ShieldCheck,
  Sparkles,
  Square,
  Trash2,
} from 'lucide-vue-next'
import type { AskSource } from '@/api'
import { supportsBackgroundAI } from '@/reader/format'
import { useBookAsk } from '../useBookAsk'

const props = defineProps<{
  bookId: string
  currentProgress: number
  format?: string
}>()

const emit = defineEmits<{
  jumpProgress: [fraction: number]
  openRecap: []
}>()

const { t, locale } = useI18n()

const formatSupported = computed(() => supportsBackgroundAI(props.format))

const progressPct = computed(() =>
  Math.round(Math.max(0, Math.min(1, props.currentProgress)) * 100),
)

const ask = useBookAsk(
  () => props.bookId,
  () => props.currentProgress,
  () => locale.value,
)

const draft = ref('')
const listRef = ref<HTMLElement | null>(null)

const starterQuestions = computed(() => [
  t('ask.starterSummary'),
  t('ask.starterConflict'),
  t('ask.starterCharacters'),
])

watch(
  () => props.bookId,
  () => {
    ask.clear()
  },
)

watch(
  () => [ask.messages.value.length, ask.messages.value[ask.messages.value.length - 1]?.content],
  async () => {
    await nextTick()
    if (listRef.value) {
      listRef.value.scrollTop = listRef.value.scrollHeight
    }
  },
)

async function submit(text?: string): Promise<void> {
  const q = (text ?? draft.value).trim()
  if (!q || ask.isBusy.value) return
  if (text === undefined) draft.value = ''
  await ask.send(q)
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    void submit()
  }
}

function formatSourceLabel(src: AskSource): string {
  const pct = Math.round(src.progressStart * 100)
  const title = src.chapterTitle?.trim()
  if (title) return `${title} · ${pct}%`
  return `${t('ask.chapterN', { n: src.chapterIndex + 1 })} · ${pct}%`
}
</script>

<template>
  <div class="flex h-full flex-col overflow-hidden" data-testid="ask-panel">
    <!-- 顶部防剧透状态与快捷操作 -->
    <div class="mb-2 flex shrink-0 items-center justify-between gap-1.5 rounded-lg bg-[var(--color-surface-sunken)] px-2.5 py-1.5 text-[11px]">
      <span class="flex items-center gap-1.5 font-medium text-[var(--color-text-secondary)]">
        <ShieldCheck aria-hidden="true" class="h-3.5 w-3.5 shrink-0 text-[var(--color-accent)]" />
        <span>{{ t('ask.spoilerFreeBadge', { n: progressPct }) }}</span>
      </span>

      <div class="flex items-center gap-1">
        <button
          v-if="props.bookId && formatSupported && progressPct >= 1"
          type="button"
          data-testid="ask-open-recap"
          class="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-[var(--color-accent)] transition hover:bg-[var(--color-surface)]"
          :title="t('recap.triggerTooltip')"
          @click="emit('openRecap')"
        >
          <History aria-hidden="true" class="h-3 w-3" />
          <span>{{ t('recap.shortTitle') }}</span>
        </button>

        <button
          v-if="ask.messages.value.length > 0"
          type="button"
          data-testid="ask-clear"
          class="rounded p-1 text-[var(--color-text-tertiary)] transition hover:bg-[var(--color-surface)] hover:text-[var(--color-text-primary)]"
          :title="t('ask.clear')"
          @click="ask.clear()"
        >
          <Trash2 aria-hidden="true" class="h-3 w-3" />
        </button>
      </div>
    </div>

    <!-- 不支持或未同步云端提示 -->
    <div
      v-if="!formatSupported"
      class="flex flex-1 flex-col items-center justify-center px-4 text-center text-xs text-[var(--color-text-secondary)]"
    >
      <BookOpen aria-hidden="true" class="mb-2 h-6 w-6 opacity-50" />
      <p>{{ t('ask.unsupportedFormat') }}</p>
    </div>

    <div
      v-else-if="!props.bookId"
      class="flex flex-1 flex-col items-center justify-center px-4 text-center text-xs text-[var(--color-text-secondary)]"
    >
      <Sparkles aria-hidden="true" class="mb-2 h-6 w-6 opacity-50" />
      <p>{{ t('ask.cloudRequired') }}</p>
    </div>

    <template v-else>
      <!-- 消息区 -->
      <div ref="listRef" class="flex-1 space-y-2.5 overflow-y-auto pr-0.5">
        <!-- 未登录 / 未同步提示 -->
        <div
          v-if="ask.authError.value"
          class="rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs text-warning-fg"
        >
          {{ t('ask.signInRequired') }}
        </div>
        <div
          v-if="ask.notFound.value"
          class="rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs text-warning-fg"
        >
          {{ t('ask.cloudRequired') }}
        </div>

        <!-- 空态引导 -->
        <div
          v-if="ask.messages.value.length === 0"
          class="flex flex-col gap-2 py-4 text-xs text-[var(--color-text-secondary)]"
        >
          <p class="px-1 leading-relaxed text-[var(--color-text-tertiary)]">
            {{ t('ask.emptyHint') }}
          </p>
          <button
            v-for="q in starterQuestions"
            :key="q"
            type="button"
            class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-2 text-left text-xs text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)]/60 hover:bg-[var(--color-surface-sunken)]"
            @click="void submit(q)"
          >
            {{ q }}
          </button>
        </div>

        <!-- 对话气泡 -->
        <div
          v-for="msg in ask.messages.value"
          :key="msg.id"
          class="flex flex-col gap-1"
          :class="msg.role === 'user' ? 'items-end' : 'items-start'"
        >
          <div
            class="max-w-[94%] whitespace-pre-wrap break-words rounded-xl px-3 py-2 text-xs leading-relaxed"
            :class="
              msg.role === 'user'
                ? 'bg-[var(--color-accent)] text-[var(--color-accent-contrast)]'
                : 'border border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-primary)]'
            "
          >
            <template v-if="msg.error">
              <span class="text-danger-fg">{{ msg.error }}</span>
            </template>
            <template v-else-if="msg.content">
              {{ msg.content }}
              <span v-if="msg.streaming" class="ml-0.5 inline-block h-3 w-1.5 animate-pulse bg-current align-middle" />
            </template>
            <template v-else-if="msg.streaming">
              <span class="text-[var(--color-text-tertiary)]">
                {{
                  ask.status.value === 'indexing'
                    ? t('ask.indexing')
                    : t('ask.thinking')
                }}
              </span>
            </template>
          </div>

          <!-- 可点击回跳原文的引用片段 -->
          <div
            v-if="msg.role === 'assistant' && msg.sources && msg.sources.length > 0"
            class="mt-0.5 flex max-w-full flex-wrap gap-1"
          >
            <button
              v-for="src in msg.sources"
              :key="src.passageIndex"
              type="button"
              data-testid="ask-source-chip"
              class="group max-w-full truncate rounded-md border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-secondary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)]"
              :title="src.snippet"
              @click="emit('jumpProgress', src.progressStart)"
            >
              [{{ src.n }}] {{ formatSourceLabel(src) }}
            </button>
          </div>
        </div>
      </div>

      <!-- 底部输入框 -->
      <div class="mt-2 shrink-0 border-t border-[var(--color-border-subtle)] pt-2">
        <div class="flex items-end gap-1.5">
          <textarea
            v-model="draft"
            rows="2"
            data-testid="ask-input"
            class="min-h-[38px] max-h-24 flex-1 resize-none rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] placeholder-[var(--color-text-tertiary)] outline-none focus:border-[var(--color-accent)]"
            :placeholder="t('ask.placeholder')"
            @keydown="onKeydown"
          />
          <button
            v-if="ask.isBusy.value"
            type="button"
            data-testid="ask-stop"
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-danger/15 text-danger-fg transition hover:bg-danger/25"
            :title="t('ask.stop')"
            @click="ask.cancel()"
          >
            <Square aria-hidden="true" class="h-3.5 w-3.5 fill-current" />
          </button>
          <button
            v-else
            type="button"
            data-testid="ask-send"
            :disabled="draft.trim() === ''"
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--color-accent)] text-[var(--color-accent-contrast)] transition disabled:opacity-40"
            :title="t('ask.send')"
            @click="void submit()"
          >
            <Send aria-hidden="true" class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </template>
  </div>
</template>
