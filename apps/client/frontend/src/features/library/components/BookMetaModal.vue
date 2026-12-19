<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ImagePlus, RotateCcw, Star, X } from 'lucide-vue-next'
import type { BookRecord } from '@/platform'
import type { BookOrgMeta, ReadingState } from '../stores/bookMetaStore'

const props = defineProps<{
  open: boolean
  book: BookRecord | null
  meta: BookOrgMeta
  progress: number
  existingCollections: string[]
}>()

const emit = defineEmits<{
  close: []
  save: [patch: Partial<BookOrgMeta>]
}>()

const { t } = useI18n()

const titleDraft = ref('')
const authorDraft = ref('')
const stateDraft = ref<ReadingState>('unread')
const ratingDraft = ref<number>(0)
const tagsDraft = ref<string[]>([])
const collectionsDraft = ref<string[]>([])
const coverDraft = ref<string | undefined>(undefined)
const tagInput = ref('')
const collectionInput = ref('')

const STATES: ReadingState[] = ['unread', 'reading', 'finished', 'archived']

watch(
  () => [props.open, props.book?.id],
  () => {
    if (!props.open || !props.book) return
    titleDraft.value = props.meta.customTitle?.trim() || props.book.title
    authorDraft.value = props.meta.customAuthor?.trim() || props.book.author || ''
    stateDraft.value =
      props.meta.readingState ??
      (props.progress >= 98 ? 'finished' : props.progress > 0 ? 'reading' : 'unread')
    ratingDraft.value = props.meta.rating ?? 0
    tagsDraft.value = [...(props.meta.tags ?? [])]
    collectionsDraft.value = [...(props.meta.collections ?? [])]
    coverDraft.value = props.meta.customCoverDataUrl
    tagInput.value = ''
    collectionInput.value = ''
  },
  { immediate: true },
)

function addTag(): void {
  const parts = tagInput.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
  for (const p of parts) {
    if (!tagsDraft.value.includes(p)) tagsDraft.value.push(p)
  }
  tagInput.value = ''
}

function removeTag(tag: string): void {
  tagsDraft.value = tagsDraft.value.filter((t) => t !== tag)
}

function addCollection(name?: string): void {
  const raw = name ?? collectionInput.value
  const parts = raw.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
  for (const p of parts) {
    if (!collectionsDraft.value.includes(p)) collectionsDraft.value.push(p)
  }
  if (name === undefined) collectionInput.value = ''
}

function removeCollection(col: string): void {
  collectionsDraft.value = collectionsDraft.value.filter((c) => c !== col)
}

function onCoverChange(event: Event): void {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    const src = typeof reader.result === 'string' ? reader.result : ''
    if (!src) return
    const img = new Image()
    img.onload = () => {
      const maxW = 360
      const maxH = 480
      const scale = Math.min(1, maxW / img.width, maxH / img.height)
      const w = Math.max(1, Math.round(img.width * scale))
      const h = Math.max(1, Math.round(img.height * scale))
      const canvas = document.createElement('canvas')
      canvas.width = w
      canvas.height = h
      const ctx = canvas.getContext('2d')
      if (ctx) {
        ctx.drawImage(img, 0, 0, w, h)
        coverDraft.value = canvas.toDataURL('image/jpeg', 0.82)
      } else {
        coverDraft.value = src
      }
    }
    img.src = src
  }
  reader.readAsDataURL(file)
}

function handleSave(): void {
  if (tagInput.value.trim()) addTag()
  if (collectionInput.value.trim()) addCollection()
  emit('save', {
    customTitle: titleDraft.value.trim() || undefined,
    customAuthor: authorDraft.value.trim(),
    readingState: stateDraft.value,
    rating: ratingDraft.value > 0 ? ratingDraft.value : undefined,
    tags: tagsDraft.value,
    collections: collectionsDraft.value,
    customCoverDataUrl: coverDraft.value,
  })
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="props.open && props.book"
      data-testid="book-meta-modal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-md rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-5 shadow-2xl">
        <div class="mb-4 flex items-center justify-between">
          <h2 class="text-sm font-semibold text-[var(--color-text-primary)]">
            {{ t('library.editMetaTitle') }}
          </h2>
          <button
            type="button"
            class="rounded-lg p-1 text-[var(--color-text-tertiary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
            @click="emit('close')"
          >
            <X aria-hidden="true" class="h-4 w-4" />
          </button>
        </div>

        <div class="space-y-3.5 text-xs">
          <!-- 封面预览与更换 -->
          <div class="flex items-center gap-3">
            <div class="flex h-20 w-14 shrink-0 items-center justify-center overflow-hidden rounded-md border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] text-[10px] text-[var(--color-text-tertiary)]">
              <img
                v-if="coverDraft"
                :src="coverDraft"
                alt=""
                class="h-full w-full object-cover"
              >
              <span v-else>{{ props.book.format.toUpperCase() }}</span>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <label class="inline-flex cursor-pointer items-center gap-1 rounded-lg border border-[var(--color-border-subtle)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)]">
                <ImagePlus aria-hidden="true" class="h-3.5 w-3.5" />
                <span>{{ t('library.changeCover') }}</span>
                <input type="file" accept="image/*" class="hidden" @change="onCoverChange">
              </label>
              <button
                v-if="coverDraft"
                type="button"
                class="inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
                @click="coverDraft = undefined"
              >
                <RotateCcw aria-hidden="true" class="h-3 w-3" />
                <span>{{ t('library.resetCover') }}</span>
              </button>
            </div>
          </div>

          <!-- 书名 & 作者 -->
          <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <label class="block">
              <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldTitle') }}</span>
              <input
                v-model="titleDraft"
                type="text"
                data-testid="meta-title-input"
                class="w-full rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] outline-none focus:border-[var(--color-accent)]"
              >
            </label>
            <label class="block">
              <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldAuthor') }}</span>
              <input
                v-model="authorDraft"
                type="text"
                data-testid="meta-author-input"
                class="w-full rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] outline-none focus:border-[var(--color-accent)]"
              >
            </label>
          </div>

          <!-- 阅读状态 & 评分 -->
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldState') }}</span>
              <div class="flex flex-wrap gap-1">
                <button
                  v-for="s in STATES"
                  :key="s"
                  type="button"
                  class="rounded-md px-2 py-1 text-[11px] transition"
                  :class="
                    stateDraft === s
                      ? 'bg-[var(--color-accent)] font-medium text-[var(--color-accent-contrast)]'
                      : 'bg-[var(--color-surface-sunken)] text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]'
                  "
                  @click="stateDraft = s"
                >
                  {{ t(`library.state_${s}`) }}
                </button>
              </div>
            </div>

            <div>
              <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldRating') }}</span>
              <div class="flex items-center gap-0.5">
                <button
                  v-for="n in 5"
                  :key="n"
                  type="button"
                  class="p-0.5 transition"
                  @click="ratingDraft = ratingDraft === n ? 0 : n"
                >
                  <Star
                    aria-hidden="true"
                    class="h-4 w-4"
                    :class="n <= ratingDraft ? 'fill-amber-400 text-amber-400' : 'text-[var(--color-text-tertiary)]'"
                  />
                </button>
              </div>
            </div>
          </div>

          <!-- 书架/合集 -->
          <div>
            <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldCollections') }}</span>
            <div class="flex gap-1.5">
              <input
                v-model="collectionInput"
                type="text"
                :placeholder="t('library.collectionPlaceholder')"
                class="flex-1 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] outline-none focus:border-[var(--color-accent)]"
                @keydown.enter.prevent="addCollection()"
              >
              <button
                type="button"
                class="rounded-lg border border-[var(--color-border-subtle)] px-2.5 py-1 text-xs hover:border-[var(--color-accent)]"
                @click="addCollection()"
              >
                +
              </button>
            </div>
            <div v-if="collectionsDraft.length > 0" class="mt-1.5 flex flex-wrap gap-1">
              <span
                v-for="c in collectionsDraft"
                :key="c"
                class="inline-flex items-center gap-1 rounded-full bg-[var(--color-accent)]/12 px-2 py-0.5 text-[11px] text-[var(--color-accent)]"
              >
                {{ c }}
                <button type="button" @click="removeCollection(c)">×</button>
              </span>
            </div>
            <div
              v-if="props.existingCollections.filter((c) => !collectionsDraft.includes(c)).length > 0"
              class="mt-1.5 flex flex-wrap items-center gap-1 text-[10px] text-[var(--color-text-tertiary)]"
            >
              <span>{{ t('library.quickPick') }}:</span>
              <button
                v-for="c in props.existingCollections.filter((x) => !collectionsDraft.includes(x))"
                :key="c"
                type="button"
                class="rounded bg-[var(--color-surface-sunken)] px-1.5 py-0.5 hover:text-[var(--color-text-primary)]"
                @click="addCollection(c)"
              >
                + {{ c }}
              </button>
            </div>
          </div>

          <!-- 标签 -->
          <div>
            <span class="mb-1 block text-[var(--color-text-secondary)]">{{ t('library.fieldTags') }}</span>
            <div class="flex gap-1.5">
              <input
                v-model="tagInput"
                type="text"
                :placeholder="t('library.tagPlaceholder')"
                class="flex-1 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1.5 text-xs text-[var(--color-text-primary)] outline-none focus:border-[var(--color-accent)]"
                @keydown.enter.prevent="addTag()"
              >
              <button
                type="button"
                class="rounded-lg border border-[var(--color-border-subtle)] px-2.5 py-1 text-xs hover:border-[var(--color-accent)]"
                @click="addTag()"
              >
                +
              </button>
            </div>
            <div v-if="tagsDraft.length > 0" class="mt-1.5 flex flex-wrap gap-1">
              <span
                v-for="tag in tagsDraft"
                :key="tag"
                class="inline-flex items-center gap-1 rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[11px] text-[var(--color-text-secondary)]"
              >
                #{{ tag }}
                <button type="button" @click="removeTag(tag)">×</button>
              </span>
            </div>
          </div>
        </div>

        <div class="mt-5 flex justify-end gap-2 text-xs">
          <button
            type="button"
            class="rounded-lg border border-[var(--color-border-subtle)] px-3 py-1.5 text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
            @click="emit('close')"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="button"
            data-testid="meta-save-btn"
            class="rounded-lg bg-[var(--color-accent)] px-3.5 py-1.5 font-medium text-[var(--color-accent-contrast)] hover:opacity-90"
            @click="handleSave"
          >
            {{ t('common.save') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
