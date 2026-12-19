<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Check, CloudUpload, Pencil, Star, Trash2 } from 'lucide-vue-next'
import type { BookRecord } from '@/platform'
import type { ReadingState } from '../stores/bookMetaStore'

const props = defineProps<{
  book: BookRecord
  displayTitle: string
  displayAuthor: string
  coverUrl?: string
  progress: number
  readingState: ReadingState
  rating?: number
  tags: string[]
  collections: string[]
  inCloud: boolean
  uploading: boolean
  removable: boolean
}>()

const emit = defineEmits<{
  edit: []
  upload: []
  remove: []
}>()

const { t } = useI18n()

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}
</script>

<template>
  <article
    data-testid="book-list-row"
    :data-book-id="props.book.id"
    class="flex items-center gap-3 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-3 py-2.5 transition hover:border-[var(--color-accent)]/50"
  >
    <!-- 迷你封面 -->
    <RouterLink
      :to="`/reader/${props.book.id}`"
      class="flex h-12 w-9 shrink-0 items-center justify-center overflow-hidden rounded bg-[var(--color-surface-sunken)] text-[9px] font-semibold uppercase text-[var(--color-text-tertiary)]"
    >
      <img v-if="props.coverUrl" :src="props.coverUrl" alt="" class="h-full w-full object-cover">
      <span v-else>{{ props.book.format }}</span>
    </RouterLink>

    <!-- 书名、作者与标签 -->
    <div class="min-w-0 flex-1">
      <div class="flex items-center gap-2">
        <RouterLink
          :to="`/reader/${props.book.id}`"
          class="truncate text-sm font-medium text-[var(--color-text-primary)] hover:text-[var(--color-accent)]"
        >
          {{ props.displayTitle }}
        </RouterLink>
        <span class="shrink-0 rounded bg-[var(--color-surface-sunken)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-tertiary)]">
          {{ t(`library.state_${props.readingState}`) }}
        </span>
        <span
          v-if="props.rating && props.rating > 0"
          class="hidden shrink-0 items-center gap-0.5 text-[10px] text-amber-500 sm:inline-flex"
        >
          <Star aria-hidden="true" class="h-3 w-3 fill-current" />
          {{ props.rating }}
        </span>
      </div>

      <div class="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--color-text-secondary)]">
        <span class="truncate">{{ props.displayAuthor || '—' }}</span>
        <span class="opacity-50">·</span>
        <span>{{ props.book.format.toUpperCase() }}</span>
        <span class="opacity-50">·</span>
        <span>{{ formatSize(props.book.sizeBytes) }}</span>
        <span
          v-for="c in props.collections.slice(0, 2)"
          :key="'c-' + c"
          class="rounded-full bg-[var(--color-accent)]/10 px-1.5 py-0.2 text-[10px] text-[var(--color-accent)]"
        >
          {{ c }}
        </span>
        <span
          v-for="tag in props.tags.slice(0, 3)"
          :key="'t-' + tag"
          class="rounded-full bg-[var(--color-surface-sunken)] px-1.5 py-0.2 text-[10px] text-[var(--color-text-tertiary)]"
        >
          #{{ tag }}
        </span>
      </div>
    </div>

    <!-- 进度条 -->
    <div class="hidden w-24 shrink-0 sm:block">
      <div class="h-1.5 w-full overflow-hidden rounded-full bg-[var(--color-surface-sunken)]">
        <div
          class="h-full rounded-full bg-[var(--color-accent)]"
          :style="{ width: `${Math.min(100, Math.max(0, props.progress))}%` }"
        />
      </div>
      <p class="mt-0.5 text-right text-[10px] tabular-nums text-[var(--color-text-tertiary)]">
        {{ props.progress }}%
      </p>
    </div>

    <!-- 操作区 -->
    <div class="flex shrink-0 items-center gap-1">
      <button
        type="button"
        class="inline-flex h-8 w-8 items-center justify-center rounded-md text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-accent)]"
        :title="t('library.editMetaTitle')"
        @click="emit('edit')"
      >
        <Pencil aria-hidden="true" class="h-3.5 w-3.5" />
      </button>
      <button
        v-if="!props.inCloud"
        type="button"
        :disabled="props.uploading"
        class="inline-flex h-8 w-8 items-center justify-center rounded-md text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-accent)] disabled:opacity-50"
        :title="t('library.cloudUpload')"
        @click="emit('upload')"
      >
        <CloudUpload aria-hidden="true" class="h-3.5 w-3.5" />
      </button>
      <span
        v-else
        class="inline-flex h-8 w-8 items-center justify-center text-success-fg"
        :title="t('library.cloudUploaded')"
      >
        <Check aria-hidden="true" class="h-3.5 w-3.5" />
      </span>
      <button
        v-if="props.removable"
        type="button"
        class="inline-flex h-8 w-8 items-center justify-center rounded-md text-[var(--color-text-secondary)] transition hover:text-danger-fg"
        :title="t('library.delete')"
        @click="emit('remove')"
      >
        <Trash2 aria-hidden="true" class="h-3.5 w-3.5" />
      </button>
    </div>
  </article>
</template>
