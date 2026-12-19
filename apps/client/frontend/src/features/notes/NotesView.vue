<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { BookOpen, Check, Copy, Download, FileText, Search, StickyNote } from 'lucide-vue-next'
import { useLibraryStore } from '@/features/library/stores/libraryStore'
import ReadingHeatmapCard from '@/features/stats/components/ReadingHeatmapCard.vue'
import {
  collectAllLocalNotes,
  downloadTextFile,
  exportNotesToAnkiCsv,
  exportNotesToObsidianMarkdown,
  type AggregatedNote,
} from './notesAggregator'

const { t } = useI18n()
const router = useRouter()
const library = useLibraryStore()

const query = ref('')
const selectedBookId = ref('')
const typeFilter = ref<'all' | 'highlight' | 'note' | 'bookmark'>('all')
const copiedNotice = ref(false)
const notes = ref<AggregatedNote[]>([])

function reloadNotes(): void {
  notes.value = collectAllLocalNotes(library.displayBooks)
}

onMounted(async () => {
  if (library.books.length === 0) {
    await library.refresh()
  }
  reloadNotes()
})

const bookOptions = computed(() => {
  const map = new Map<string, string>()
  for (const n of notes.value) {
    if (!map.has(n.bookId)) map.set(n.bookId, n.bookTitle)
  }
  return Array.from(map.entries()).map(([id, title]) => ({ id, title }))
})

const filteredNotes = computed<AggregatedNote[]>(() => {
  const q = query.value.trim().toLowerCase()
  return notes.value.filter((n) => {
    if (selectedBookId.value && n.bookId !== selectedBookId.value) return false
    if (typeFilter.value === 'highlight' && n.annotation.type !== 'highlight' && n.annotation.type !== 'underline') {
      return false
    }
    if (typeFilter.value === 'note' && !n.annotation.note) return false
    if (typeFilter.value === 'bookmark' && n.annotation.type !== 'bookmark') return false
    if (!q) return true
    return (
      n.bookTitle.toLowerCase().includes(q) ||
      n.bookAuthor.toLowerCase().includes(q) ||
      (n.annotation.text ?? '').toLowerCase().includes(q) ||
      (n.annotation.note ?? '').toLowerCase().includes(q) ||
      (n.annotation.chapterTitle ?? '').toLowerCase().includes(q)
    )
  })
})

async function handleCopyMarkdown(): Promise<void> {
  if (filteredNotes.value.length === 0) return
  const md = exportNotesToObsidianMarkdown(filteredNotes.value)
  try {
    await navigator.clipboard.writeText(md)
    copiedNotice.value = true
    setTimeout(() => {
      copiedNotice.value = false
    }, 2000)
  } catch {
    downloadTextFile('hpf-reading-notes.md', md, 'text/markdown;charset=utf-8')
  }
}

function handleExportObsidian(): void {
  if (filteredNotes.value.length === 0) return
  const md = exportNotesToObsidianMarkdown(filteredNotes.value)
  const dateStr = new Date().toISOString().slice(0, 10)
  downloadTextFile(`hpf-notes-${dateStr}.md`, md, 'text/markdown;charset=utf-8')
}

function handleExportAnki(): void {
  if (filteredNotes.value.length === 0) return
  const csv = exportNotesToAnkiCsv(filteredNotes.value)
  const dateStr = new Date().toISOString().slice(0, 10)
  downloadTextFile(`hpf-anki-${dateStr}.csv`, csv, 'text/csv;charset=utf-8')
}

function jumpToOriginal(entry: AggregatedNote): void {
  void router.push({
    name: 'reader',
    params: { bookId: entry.bookId },
    query: entry.annotation.cfi ? { cfi: entry.annotation.cfi } : undefined,
  })
}
</script>

<template>
  <section
    data-testid="notes-center"
    class="mx-auto w-full max-w-6xl space-y-6 px-4 py-6 sm:px-6 sm:py-8"
  >
    <!-- 顶部阅读统计与热力图看板 -->
    <ReadingHeatmapCard />

    <!-- 全局笔记中心 -->
    <div class="rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-5 shadow-sm">
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="flex items-center gap-2 text-lg font-semibold text-[var(--color-text-primary)]">
            <StickyNote class="h-5 w-5 text-[var(--color-accent)]" aria-hidden="true" />
            <span>{{ t('notesCenter.title') }}</span>
            <span class="rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-xs font-medium tabular-nums text-[var(--color-text-secondary)]">
              {{ filteredNotes.length }}
            </span>
          </h1>
          <p class="mt-0.5 text-xs text-[var(--color-text-secondary)]">
            {{ t('notesCenter.subtitle') }}
          </p>
        </div>

        <!-- PKM 导出按钮组（Obsidian / Anki） -->
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            data-testid="notes-copy-md"
            class="inline-flex items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)] disabled:opacity-50"
            :disabled="filteredNotes.length === 0"
            @click="handleCopyMarkdown"
          >
            <Check v-if="copiedNotice" class="h-3.5 w-3.5 text-success-fg" aria-hidden="true" />
            <Copy v-else class="h-3.5 w-3.5" aria-hidden="true" />
            <span>{{ copiedNotice ? t('notesCenter.copied') : t('notesCenter.copyMd') }}</span>
          </button>

          <button
            type="button"
            data-testid="notes-export-obsidian"
            class="inline-flex items-center gap-1.5 rounded-lg bg-[var(--color-accent)] px-3 py-1.5 text-xs font-semibold text-white shadow-sm transition hover:opacity-90 disabled:opacity-50"
            :disabled="filteredNotes.length === 0"
            @click="handleExportObsidian"
          >
            <FileText class="h-3.5 w-3.5" aria-hidden="true" />
            <span>{{ t('notesCenter.exportObsidian') }}</span>
          </button>

          <button
            type="button"
            data-testid="notes-export-anki"
            class="inline-flex items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-3 py-1.5 text-xs font-medium text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)] disabled:opacity-50"
            :disabled="filteredNotes.length === 0"
            @click="handleExportAnki"
          >
            <Download class="h-3.5 w-3.5" aria-hidden="true" />
            <span>{{ t('notesCenter.exportAnki') }}</span>
          </button>
        </div>
      </div>

      <!-- 搜索与筛选条 -->
      <div class="mb-4 flex flex-wrap items-center gap-2">
        <div class="flex min-w-[200px] flex-1 items-center gap-2 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3 py-1.5">
          <Search class="h-4 w-4 text-[var(--color-text-tertiary)]" aria-hidden="true" />
          <input
            v-model="query"
            data-testid="notes-search-input"
            type="text"
            :placeholder="t('notesCenter.searchPlaceholder')"
            class="min-w-0 flex-1 bg-transparent text-sm text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:outline-none"
          />
        </div>

        <select
          v-model="selectedBookId"
          class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3 py-1.5 text-xs text-[var(--color-text-primary)] focus:outline-none"
        >
          <option value="">{{ t('notesCenter.allBooks') }}</option>
          <option v-for="b in bookOptions" :key="b.id" :value="b.id">{{ b.title }}</option>
        </select>

        <div class="inline-flex rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5 text-xs">
          <button
            v-for="tab in (['all', 'highlight', 'note', 'bookmark'] as const)"
            :key="tab"
            type="button"
            class="rounded-lg px-2.5 py-1 font-medium transition"
            :class="typeFilter === tab ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm' : 'text-[var(--color-text-secondary)]'"
            @click="typeFilter = tab"
          >
            {{ t(`notesCenter.filter.${tab}`) }}
          </button>
        </div>
      </div>

      <!-- 笔记列表 -->
      <div v-if="filteredNotes.length === 0" class="py-12 text-center text-sm text-[var(--color-text-tertiary)]">
        {{ t('notesCenter.empty') }}
      </div>

      <div v-else class="space-y-3">
        <article
          v-for="entry in filteredNotes"
          :key="`${entry.bookId}:${entry.annotation.id}`"
          class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-4 transition hover:border-[var(--color-accent)]/40"
        >
          <div class="mb-2 flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--color-text-tertiary)]">
            <div class="flex items-center gap-2 min-w-0">
              <span class="truncate font-semibold text-[var(--color-text-primary)]">{{ entry.bookTitle }}</span>
              <span v-if="entry.annotation.chapterTitle" class="truncate">· {{ entry.annotation.chapterTitle }}</span>
              <span v-if="typeof entry.annotation.progression === 'number'" class="tabular-nums">
                · {{ Math.round(entry.annotation.progression) }}%
              </span>
            </div>
            <button
              type="button"
              class="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-0.5 text-xs font-medium text-[var(--color-accent)] hover:bg-[var(--color-accent)]/10"
              @click="jumpToOriginal(entry)"
            >
              <BookOpen class="h-3.5 w-3.5" aria-hidden="true" />
              <span>{{ t('notesCenter.jumpOriginal') }}</span>
            </button>
          </div>

          <blockquote
            v-if="entry.annotation.text"
            class="border-l-2 border-[var(--color-accent)]/60 pl-3 text-sm leading-relaxed text-[var(--color-text-primary)]"
          >
            {{ entry.annotation.text }}
          </blockquote>

          <p
            v-if="entry.annotation.note"
            class="mt-2 rounded-lg bg-[var(--color-surface-sunken)]/70 px-3 py-2 text-xs leading-relaxed text-[var(--color-text-secondary)]"
          >
            {{ entry.annotation.note }}
          </p>
        </article>
      </div>
    </div>
  </section>
</template>
