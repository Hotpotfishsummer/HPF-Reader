<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AnnotationItem } from '../annotationStore'
import type { FoliateEngine } from '../useFoliateEngine'
import ReaderSearchPanel from './ReaderSearchPanel.vue'
import CharacterGraphPanel from '../../features/graph/components/CharacterGraphPanel.vue'
import AskPanel from '../../features/ask/components/AskPanel.vue'
import { Bookmark, MessageSquareQuote, Network, Pencil, StickyNote, X } from 'lucide-vue-next'

export type DrawerTab = 'toc' | 'annotations' | 'bookmarks' | 'search' | 'graph' | 'ask'

const props = defineProps<{
  tab: DrawerTab
  toc: Array<{ label: string; target: string | number }>
  annotations: AnnotationItem[]
  engine: FoliateEngine
  bookTitle: string
  compact?: boolean
  showClose?: boolean
  /** 当前书 id（人物图谱等按书面板用）。 */
  bookId?: string
  /** 当前书格式（供图谱面板判断 PDF/CBZ 等格式是否支持后台 AI）。 */
  bookFormat?: string
  /** 当前全书阅读进度（0..1，lastLocation.fraction），图谱按它做与目录无关的防剧透过滤。 */
  currentProgress?: number
  /** 桌面端点击图谱直接开独立窗口时，隐藏抽屉内冗余的图谱 Tab。 */
  hideGraphTab?: boolean
}>()

const emit = defineEmits<{
  'update:tab': [tab: DrawerTab]
  jumpToc: [target: string | number]
  jumpAnnotation: [ann: AnnotationItem]
  jumpCfi: [cfi: string]
  jumpProgress: [fraction: number]
  openRecap: []
  deleteAnnotation: [ann: AnnotationItem]
  editNote: [ann: AnnotationItem]
  close: []
}>()

const { t } = useI18n()

// 标注子筛选：全部 / 高亮 / 划线 / 想法
type FilterKind = 'all' | 'highlight' | 'underline' | 'note'
const filterKind = ref<FilterKind>('all')
const annotationSearch = ref('')
const exportCopied = ref(false)

const highlightsAndNotes = computed(() => {
  return props.annotations.filter((a) => a.type !== 'bookmark')
})

const bookmarks = computed(() => {
  return props.annotations.filter((a) => a.type === 'bookmark')
})

const bookmarkSearch = ref('')
const filteredBookmarks = computed(() => {
  const q = bookmarkSearch.value.trim().toLowerCase()
  if (!q) return bookmarks.value
  return bookmarks.value.filter((b) => {
    const title = (b.chapterTitle ?? '').toLowerCase()
    const text = (b.text ?? '').toLowerCase()
    const note = (b.note ?? '').toLowerCase()
    return title.includes(q) || text.includes(q) || note.includes(q)
  })
})

const filteredAnnotations = computed(() => {
  const query = annotationSearch.value.trim().toLowerCase()
  return highlightsAndNotes.value.filter((ann) => {
    if (filterKind.value === 'highlight' && (ann.type !== 'highlight' || ann.note)) return false
    if (filterKind.value === 'underline' && ann.type !== 'underline') return false
    if (filterKind.value === 'note' && !ann.note) return false
    if (query) {
      const matchText = ann.text?.toLowerCase().includes(query) ?? false
      const matchNote = ann.note?.toLowerCase().includes(query) ?? false
      if (!matchText && !matchNote) return false
    }
    return true
  })
})

async function copyMarkdownExport(): Promise<void> {
  const lines: string[] = [
    `# 《${props.bookTitle || t('reader.title')}》读书笔记`,
    `> 导出时间：${new Date().toLocaleString()}`,
    '',
  ]

  const grouped = new Map<string, AnnotationItem[]>()
  for (const ann of highlightsAndNotes.value) {
    const chap = ann.chapterTitle || t('reader.title')
    if (!grouped.has(chap)) grouped.set(chap, [])
    grouped.get(chap)!.push(ann)
  }

  for (const [chap, items] of grouped.entries()) {
    lines.push(`## ${chap}`)
    for (const it of items) {
      const kindLabel = it.note ? '想法' : it.type === 'underline' ? '划线' : '高亮'
      const timeStr = it.createdAt ? it.createdAt.slice(0, 10) : ''
      if (it.text) {
        lines.push(`- ❝ ${it.text} ❞ *(${kindLabel} · ${timeStr})*`)
      }
      if (it.note) {
        lines.push(`  > 想法：${it.note}`)
      }
    }
    lines.push('')
  }

  try {
    await navigator.clipboard.writeText(lines.join('\n'))
    exportCopied.value = true
    setTimeout(() => {
      exportCopied.value = false
    }, 2000)
  } catch (err) {
    console.warn('[drawer] clipboard write failed', err)
  }
}
</script>

<template>
  <div class="flex h-full flex-col">
    <!-- 抽屉顶部 Tab 切换（无丑陋横向滚动条，触屏加大热区） -->
    <div class="mb-2.5 flex items-center justify-between gap-1.5 border-b border-[var(--color-border-subtle)] pb-2">
      <div class="drawer-tab-scroll flex min-w-0 flex-1 items-center gap-1 overflow-x-auto text-xs font-semibold">
        <button
          type="button"
          data-testid="drawer-tab-toc"
          class="drawer-tab-btn shrink-0 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'toc' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'toc')"
        >
          {{ t('reader.toc') }}
        </button>

        <button
          type="button"
          data-testid="drawer-tab-annotations"
          class="drawer-tab-btn flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'annotations' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'annotations')"
        >
          <span>{{ t('reader.annotations') }}</span>
          <span v-if="highlightsAndNotes.length > 0" class="rounded-full bg-black/10 px-1.5 py-0.2 text-[10px] tabular-nums dark:bg-white/10">
            {{ highlightsAndNotes.length }}
          </span>
        </button>

        <button
          type="button"
          data-testid="drawer-tab-bookmarks"
          class="drawer-tab-btn flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'bookmarks' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'bookmarks')"
        >
          <span>{{ t('reader.bookmark') }}</span>
          <span v-if="bookmarks.length > 0" class="rounded-full bg-black/10 px-1.5 py-0.2 text-[10px] tabular-nums dark:bg-white/10">
            {{ bookmarks.length }}
          </span>
        </button>

        <button
          type="button"
          data-testid="drawer-tab-search"
          class="drawer-tab-btn shrink-0 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'search' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'search')"
        >
          {{ t('reader.search') }}
        </button>

        <button
          v-if="!props.hideGraphTab"
          type="button"
          data-testid="drawer-tab-graph"
          class="drawer-tab-btn flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'graph' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'graph')"
        >
          <Network aria-hidden="true" class="h-3.5 w-3.5" />
          <span>{{ t('reader.graph') }}</span>
        </button>

        <button
          type="button"
          data-testid="drawer-tab-ask"
          class="drawer-tab-btn flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1.5 transition"
          :class="props.tab === 'ask' ? 'bg-[var(--color-accent)] text-white shadow-sm' : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]'"
          @click="emit('update:tab', 'ask')"
        >
          <MessageSquareQuote aria-hidden="true" class="h-3.5 w-3.5" />
          <span>{{ t('ask.tab') }}</span>
        </button>
      </div>

      <button
        v-if="props.showClose"
        type="button"
        :aria-label="t('reader.graphClose')"
        class="drawer-close-btn flex shrink-0 items-center justify-center rounded-lg text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
        @click="emit('close')"
      >
        <X aria-hidden="true" class="h-4 w-4" />
      </button>
    </div>

    <!-- 1. 目录视图 -->
    <div v-if="props.tab === 'toc'" class="flex-1 overflow-y-auto">
      <ul class="space-y-0.5">
        <li v-for="item in props.toc" :key="item.label + String(item.target)">
          <button
            type="button"
            class="drawer-toc-item w-full rounded-lg px-2.5 py-2 text-left text-sm leading-snug text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
            @click="emit('jumpToc', item.target)"
          >
            {{ item.label }}
          </button>
        </li>
      </ul>
    </div>

    <!-- 2. 标注与笔记视图 -->
    <div v-else-if="props.tab === 'annotations'" class="flex flex-1 flex-col overflow-hidden space-y-2">
      <!-- 过滤与搜索栏 -->
      <div class="space-y-1.5 shrink-0">
        <div class="flex items-center justify-between gap-1 text-[11px]">
          <div class="flex items-center gap-1">
            <button
              v-for="k in (['all', 'highlight', 'underline', 'note'] as const)"
              :key="k"
              type="button"
              class="rounded px-2 py-0.5 font-medium transition"
              :class="filterKind === k ? 'bg-[var(--color-surface-sunken)] text-[var(--color-text-primary)] font-semibold shadow-xs' : 'text-[var(--color-text-tertiary)] hover:text-[var(--color-text-secondary)]'"
              @click="filterKind = k"
            >
              {{ t(`reader.filter${k.charAt(0).toUpperCase() + k.slice(1)}s`) || k }}
            </button>
          </div>

          <button
            v-if="highlightsAndNotes.length > 0"
            type="button"
            class="shrink-0 text-[10px] text-[var(--color-accent)] hover:underline"
            :title="t('reader.exportNotes')"
            @click="copyMarkdownExport"
          >
            {{ exportCopied ? t('reader.exportCopied') : t('reader.exportNotes') }}
          </button>
        </div>

        <input
          v-model="annotationSearch"
          type="text"
          class="w-full rounded-md border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2 py-1 text-xs text-[var(--color-text-primary)] placeholder-[var(--color-text-tertiary)] outline-none focus:border-[var(--color-accent)]"
          :placeholder="t('reader.searchNotes')"
        />
      </div>

      <!-- 标注列表 -->
      <div class="flex-1 overflow-y-auto space-y-2 pr-0.5">
        <div v-if="filteredAnnotations.length === 0" class="py-8 text-center text-xs text-[var(--color-text-tertiary)]">
          {{ t('reader.annotationEmpty') }}
        </div>

        <ul v-else class="space-y-2">
          <li
            v-for="ann in filteredAnnotations"
            :key="ann.id"
            class="group rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-2.5 text-xs hover:border-[var(--color-accent)]/50 transition cursor-pointer shadow-xs"
            @click="emit('jumpAnnotation', ann)"
          >
            <div class="flex items-center justify-between text-[10px] text-[var(--color-text-tertiary)] mb-1.5">
              <span class="flex items-center gap-1.5 font-medium">
                <span
                  class="h-2 w-2 rounded-full border border-black/10"
                  :style="{ backgroundColor: (ann.color || '#fef08a').replace(/^(squiggly|strikethrough):/, '') }"
                />
                <span>
                  {{ ann.note ? t('reader.addNote') : ann.type === 'underline' ? t('reader.underline') : t('reader.addHighlight') }}
                </span>
                <span v-if="ann.progression != null" class="opacity-70">
                  · {{ ann.progression }}%
                </span>
              </span>

              <div class="flex items-center gap-1 opacity-0 group-hover:opacity-100 transition">
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:text-[var(--color-accent)]"
                  :title="t('reader.editNote')"
                  @click.stop="emit('editNote', ann)"
                >
                  <Pencil aria-hidden="true" class="h-3 w-3" />
                </button>
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:text-danger-fg"
                  :title="t('common.delete')"
                  @click.stop="emit('deleteAnnotation', ann)"
                >
                  <X aria-hidden="true" class="h-3 w-3" />
                </button>
              </div>
            </div>

            <p v-if="ann.text" class="line-clamp-2 text-[11px] text-[var(--color-text-secondary)] italic border-l-2 pl-2 border-[var(--color-accent)]">
              “{{ ann.text }}”
            </p>
            <p v-if="ann.note" class="mt-1.5 font-medium text-[var(--color-text-primary)]">
              {{ ann.note }}
            </p>
          </li>
        </ul>
      </div>
    </div>

    <!-- 3. 书签视图 -->
    <div v-else-if="props.tab === 'bookmarks'" class="flex flex-1 flex-col overflow-hidden space-y-2">
      <!-- 搜索栏 if >= 2 bookmarks -->
      <div v-if="bookmarks.length >= 2" class="shrink-0">
        <input
          v-model="bookmarkSearch"
          type="text"
          class="w-full rounded-md border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2 py-1 text-xs text-[var(--color-text-primary)] placeholder-[var(--color-text-tertiary)] outline-none focus:border-warning"
          :placeholder="t('reader.searchBookmarks') || '搜索书签…'"
        />
      </div>

      <div class="flex-1 overflow-y-auto space-y-2 pr-0.5">
        <div v-if="filteredBookmarks.length === 0" class="py-8 text-center text-xs text-[var(--color-text-tertiary)] px-4 leading-relaxed">
          {{ bookmarks.length === 0 ? t('reader.bookmarkEmpty') : (t('reader.searchNoResults') || '未找到匹配书签') }}
        </div>

        <ul v-else class="space-y-2">
          <li
            v-for="b in filteredBookmarks"
            :key="b.id"
            class="group rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-2.5 text-xs hover:border-warning/50 transition cursor-pointer shadow-xs"
            @click="emit('jumpAnnotation', b)"
          >
            <div class="flex items-center justify-between text-[10px] text-[var(--color-text-tertiary)] mb-1">
              <span class="flex items-center gap-1.5 font-semibold text-warning-fg">
                <Bookmark aria-hidden="true" class="h-3 w-3" fill="currentColor" />
                <span>{{ b.chapterTitle || t('reader.title') }}</span>
                <span v-if="b.progression != null" class="text-[var(--color-text-tertiary)] font-normal">
                  ({{ b.progression }}%)
                </span>
              </span>

              <div class="flex items-center gap-1 opacity-0 group-hover:opacity-100 transition">
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:text-warning-fg"
                  :title="t('reader.editNote')"
                  @click.stop="emit('editNote', b)"
                >
                  <Pencil aria-hidden="true" class="h-3 w-3" />
                </button>
                <button
                  type="button"
                  class="rounded px-1 text-[10px] hover:text-danger-fg"
                  :title="t('common.delete')"
                  @click.stop="emit('deleteAnnotation', b)"
                >
                  <X aria-hidden="true" class="h-3 w-3" />
                </button>
              </div>
            </div>

            <p v-if="b.text" class="line-clamp-2 text-[11px] text-[var(--color-text-secondary)] italic border-l-2 pl-2 border-warning bg-warning/5 py-0.5 rounded-r">
              “{{ b.text }}”
            </p>
            <p v-if="b.note" class="mt-1 flex items-start gap-1 text-[11px] text-[var(--color-text-primary)] bg-[var(--color-surface-sunken)] p-1 rounded font-medium">
              <StickyNote aria-hidden="true" class="mt-0.5 h-3 w-3 shrink-0 text-warning-fg" />
              {{ b.note }}
            </p>
            <p class="mt-1 text-[10px] text-[var(--color-text-tertiary)]">
              {{ b.createdAt.slice(0, 16).replace('T', ' ') }}
            </p>
          </li>
        </ul>
      </div>
    </div>

    <!-- 4. 全文搜索视图 -->
    <div v-else-if="props.tab === 'search'" class="flex-1 overflow-hidden">
      <ReaderSearchPanel
        :open="true"
        :engine="props.engine"
        :compact="props.compact"
        @jump="(cfi) => emit('jumpCfi', cfi)"
        @close="emit('update:tab', 'toc')"
      />
    </div>

    <!-- 5. 人物关系图谱视图（随阅读进度揭示，防剧透） -->
    <div v-else-if="props.tab === 'graph'" class="flex-1 overflow-hidden">
      <CharacterGraphPanel
        :book-id="props.bookId ?? ''"
        :current-progress="props.currentProgress ?? 0"
        :format="props.bookFormat"
      />
    </div>

    <!-- 6. 防剧透 AI 问书（Progress-Aware RAG） -->
    <div v-else-if="props.tab === 'ask'" class="flex-1 overflow-hidden">
      <AskPanel
        :book-id="props.bookId ?? ''"
        :current-progress="props.currentProgress ?? 0"
        :format="props.bookFormat"
        @jump-progress="(f) => emit('jumpProgress', f)"
        @open-recap="emit('openRecap')"
      />
    </div>
  </div>
</template>

<style scoped>
.drawer-tab-scroll {
  scrollbar-width: none;
  -ms-overflow-style: none;
}

.drawer-tab-scroll::-webkit-scrollbar {
  display: none;
}

.drawer-close-btn {
  width: 32px;
  height: 32px;
}

@media (pointer: coarse) {
  .drawer-tab-btn {
    min-height: 40px;
    padding-left: 12px;
    padding-right: 12px;
  }

  .drawer-toc-item {
    min-height: 44px;
    display: flex;
    align-items: center;
  }

  .drawer-close-btn {
    width: 44px;
    height: 44px;
  }
}
</style>
