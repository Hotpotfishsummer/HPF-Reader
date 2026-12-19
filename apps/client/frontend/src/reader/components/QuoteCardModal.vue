<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Copy, Download, X } from 'lucide-vue-next'
import {
  QUOTE_CARD_THEMES,
  renderQuoteCard,
  type QuoteCardThemeId,
} from '../quoteCard'

const props = defineProps<{
  open: boolean
  text: string
  bookTitle: string
  bookAuthor?: string
}>()

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()
const themeId = ref<QuoteCardThemeId>('paper')
const previewUrl = ref('')
const currentBlob = ref<Blob | null>(null)
const copied = ref(false)
const rendering = ref(false)

async function rebuild(): Promise<void> {
  if (!props.open || !props.text.trim()) return
  rendering.value = true
  try {
    const res = await renderQuoteCard({
      text: props.text,
      title: props.bookTitle,
      author: props.bookAuthor,
      themeId: themeId.value,
    })
    previewUrl.value = res.dataUrl
    currentBlob.value = res.blob
  } finally {
    rendering.value = false
  }
}

watch(() => [props.open, props.text, themeId.value] as const, () => {
  copied.value = false
  void rebuild()
})

async function copyImage(): Promise<void> {
  if (!currentBlob.value) return
  try {
    if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': currentBlob.value })])
      copied.value = true
      setTimeout(() => {
        copied.value = false
      }, 2000)
      return
    }
  } catch {
    // 剪贴板图片写入受限时回退下载
  }
  downloadPng()
}

function downloadPng(): void {
  if (!previewUrl.value) return
  const a = document.createElement('a')
  a.href = previewUrl.value
  const safeName = (props.bookTitle || 'quote').replace(/[\\/:*?"<>|]/g, '').slice(0, 24)
  a.download = `${safeName}-quote.png`
  document.body.appendChild(a)
  a.click()
  a.remove()
}
</script>

<template>
  <div
    v-if="open"
    data-testid="quote-card-modal"
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-[2px]"
    @click.self="emit('close')"
  >
    <div class="flex max-h-[90vh] w-full max-w-md flex-col overflow-hidden rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] shadow-2xl">
      <div class="flex items-center justify-between border-b border-[var(--color-border-subtle)] px-4 py-3">
        <h3 class="text-sm font-semibold text-[var(--color-text-primary)]">
          {{ t('reader.quoteCard') }}
        </h3>
        <button
          type="button"
          class="rounded p-1 text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
          @click="emit('close')"
        >
          <X aria-hidden="true" class="h-4 w-4" />
        </button>
      </div>

      <div class="flex-1 overflow-auto bg-[var(--color-surface-sunken)] p-4 flex items-center justify-center">
        <img
          v-if="previewUrl"
          :src="previewUrl"
          alt="Quote Card"
          class="max-h-[56vh] w-auto rounded-xl shadow-md"
        />
        <span v-else class="text-xs text-[var(--color-text-tertiary)]">
          {{ rendering ? '…' : '' }}
        </span>
      </div>

      <div class="space-y-3 border-t border-[var(--color-border-subtle)] p-4">
        <div class="grid grid-cols-4 gap-2">
          <button
            v-for="th in QUOTE_CARD_THEMES"
            :key="th.id"
            type="button"
            class="rounded-lg border px-2 py-1.5 text-xs font-medium transition"
            :style="{
              backgroundColor: th.cardBg,
              color: th.text,
              borderColor: themeId === th.id ? 'var(--color-accent)' : th.border,
            }"
            :class="themeId === th.id ? 'ring-2 ring-[var(--color-accent)]' : ''"
            @click="themeId = th.id"
          >
            {{ th.label }}
          </button>
        </div>

        <div class="flex items-center justify-end gap-2">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--color-text-primary)] hover:bg-[var(--color-surface-sunken)]"
            @click="copyImage"
          >
            <Check v-if="copied" aria-hidden="true" class="h-3.5 w-3.5 text-emerald-600" />
            <Copy v-else aria-hidden="true" class="h-3.5 w-3.5" />
            {{ copied ? t('reader.quoteCopied') : t('reader.quoteCopy') }}
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-lg bg-[var(--color-accent)] px-3 py-1.5 text-xs font-medium text-[var(--color-accent-contrast)] hover:opacity-90"
            @click="downloadPng"
          >
            <Download aria-hidden="true" class="h-3.5 w-3.5" />
            {{ t('reader.quoteDownload') }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
