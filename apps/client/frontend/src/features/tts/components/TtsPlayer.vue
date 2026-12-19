<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SleepTimerMode, TtsStatus } from '../useTts'
import { BookOpenCheck, Moon, Pause, Play, Square, Volume2, X } from 'lucide-vue-next'

const props = defineProps<{
  status: TtsStatus
  rate: number
  text: string
  voiceName: string
  voices: SpeechSynthesisVoice[]
  autoTurnPage: boolean
  sleepMode: SleepTimerMode
  sleepRemainingSec: number | null
}>()

const emit = defineEmits<{
  play: []
  pause: []
  resume: []
  stop: []
  'update:rate': [rate: number]
  'update:voiceName': [name: string]
  'update:autoTurnPage': [enabled: boolean]
  'update:sleepMode': [mode: SleepTimerMode]
  close: []
}>()

const { t } = useI18n()
const SPEEDS = [0.8, 1.0, 1.25, 1.5]
const SLEEP_MODES: SleepTimerMode[] = ['off', '15', '30', '60', 'chapter']

function cycleSleepMode(): void {
  const idx = SLEEP_MODES.indexOf(props.sleepMode)
  const next = SLEEP_MODES[(idx + 1) % SLEEP_MODES.length] ?? 'off'
  emit('update:sleepMode', next)
}

const sleepLabel = computed(() => {
  if (props.sleepMode === 'off') return t('reader.ttsSleepOff')
  if (props.sleepMode === 'chapter') return t('reader.ttsSleepChapter')
  if (props.sleepRemainingSec !== null) {
    const mins = Math.max(1, Math.ceil(props.sleepRemainingSec / 60))
    return t('reader.ttsSleepMin', { n: mins })
  }
  return t('reader.ttsSleepMin', { n: Number(props.sleepMode) })
})
</script>

<template>
  <div
    data-testid="tts-player"
    class="fixed bottom-12 left-1/2 z-40 -translate-x-1/2 flex max-w-[95vw] flex-wrap items-center gap-2.5 rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-4 py-2.5 text-xs shadow-2xl backdrop-blur-md"
  >
    <!-- 播放 / 暂停切换 -->
    <button
      v-if="status === 'playing'"
      type="button"
      class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-white shadow transition hover:opacity-90"
      :title="t('reader.ttsPause')"
      @click="emit('pause')"
    >
      <Pause aria-hidden="true" class="h-4 w-4" />
    </button>
    <button
      v-else-if="status === 'paused'"
      type="button"
      class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-white shadow transition hover:opacity-90"
      :title="t('reader.ttsPlay')"
      @click="emit('resume')"
    >
      <Play aria-hidden="true" class="h-4 w-4" />
    </button>
    <button
      v-else
      type="button"
      class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-white shadow transition hover:opacity-90"
      :title="t('reader.ttsPlay')"
      @click="emit('play')"
    >
      <Play aria-hidden="true" class="h-4 w-4" />
    </button>

    <!-- 停止 -->
    <button
      type="button"
      class="rounded-lg p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)]"
      :title="t('reader.ttsStop')"
      @click="emit('stop')"
    >
      <Square aria-hidden="true" class="h-3.5 w-3.5" />
    </button>

    <!-- 文本摘录预览 -->
    <div class="hidden max-w-[160px] truncate text-[var(--color-text-secondary)] sm:block">
      {{ text || t('reader.tts') }}
    </div>

    <!-- 语速调节 -->
    <div class="flex items-center gap-1 border-l border-[var(--color-border-subtle)] pl-2">
      <button
        v-for="s in SPEEDS"
        :key="s"
        type="button"
        class="rounded px-1.5 py-0.5 text-[10px] transition"
        :class="props.rate === s ? 'bg-[var(--color-accent)] font-bold text-white' : 'text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]'"
        @click="emit('update:rate', s)"
      >
        {{ s }}x
      </button>
    </div>

    <!-- 自动连读翻页 -->
    <button
      type="button"
      data-testid="tts-auto-turn"
      class="flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] transition"
      :class="
        props.autoTurnPage
          ? 'border-[var(--color-accent)]/50 bg-[var(--color-accent)]/10 text-[var(--color-accent)]'
          : 'border-[var(--color-border-subtle)] text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]'
      "
      :title="t('reader.ttsAutoTurn')"
      @click="emit('update:autoTurnPage', !props.autoTurnPage)"
    >
      <BookOpenCheck aria-hidden="true" class="h-3.5 w-3.5" />
      <span class="hidden md:inline">{{ t('reader.ttsAutoTurn') }}</span>
    </button>

    <!-- 睡眠定时器 -->
    <button
      type="button"
      data-testid="tts-sleep"
      class="flex items-center gap-1 rounded-md border px-2 py-1 text-[11px] tabular-nums transition"
      :class="
        props.sleepMode !== 'off'
          ? 'border-[var(--color-accent)]/50 bg-[var(--color-accent)]/10 text-[var(--color-accent)]'
          : 'border-[var(--color-border-subtle)] text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]'
      "
      :title="t('reader.ttsSleepTitle')"
      @click="cycleSleepMode"
    >
      <Moon aria-hidden="true" class="h-3.5 w-3.5" />
      <span>{{ sleepLabel }}</span>
    </button>

    <!-- 音色选择 -->
    <label
      v-if="props.voices.length > 0"
      class="flex items-center gap-1 border-l border-[var(--color-border-subtle)] pl-2 text-[var(--color-text-tertiary)]"
    >
      <Volume2 aria-hidden="true" class="h-3.5 w-3.5 shrink-0" />
      <select
        data-testid="tts-voice-select"
        :value="props.voiceName"
        class="max-w-[110px] truncate rounded bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[11px] text-[var(--color-text-primary)] outline-none"
        @change="emit('update:voiceName', ($event.target as HTMLSelectElement).value)"
      >
        <option value="">{{ t('reader.ttsVoiceAuto') }}</option>
        <option v-for="v in props.voices" :key="v.name" :value="v.name">
          {{ v.name }}
        </option>
      </select>
    </label>

    <!-- 关闭条 -->
    <button
      type="button"
      class="border-l border-[var(--color-border-subtle)] pl-2 text-xs text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]"
      @click="emit('close')"
    >
      <X aria-hidden="true" class="h-3.5 w-3.5" />
    </button>
  </div>
</template>
