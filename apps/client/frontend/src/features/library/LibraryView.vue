<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { usePlatform, type BookRecord } from '@/platform'
import { useViewport } from '@/app/useViewport'
import { contentId, rememberLocalFile } from '@/reader/bookSession'
import { progressSnapshot } from '@/reader/progressStore'
import BookCard from './components/BookCard.vue'
import BookListRow from './components/BookListRow.vue'
import BookMetaModal from './components/BookMetaModal.vue'
import CloudSyncPanel from './components/CloudSyncPanel.vue'
import { BookOpen, CloudUpload, LayoutGrid, List, Search, X } from 'lucide-vue-next'
import { hasCloudFile, normalizeContentHash, useLibraryStore } from './stores/libraryStore'
import {
  useBookMetaStore,
  type BookOrgMeta,
  type LibrarySortKey,
  type ReadingState,
} from './stores/bookMetaStore'
import { useAuthStore } from '@/stores/auth'
import { openAuthModal } from '@/features/auth/useAuthModal'

const { t } = useI18n()
const router = useRouter()
const platform = usePlatform()
const viewport = useViewport()
const library = useLibraryStore()
const bookMeta = useBookMetaStore()
const auth = useAuthStore()

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

const fileInputRef = ref<HTMLInputElement | null>(null)
const dragActive = ref(false)
let dragDepth = 0
const localError = ref<string | null>(null)
/** 本地缓存里的阅读百分比，用来在卡片上显示"读到哪了"。 */
const localProgress = ref<Record<string, number>>({})
/** 批量上传进行中（禁用按钮，防重复点击）。 */
const bulkUploading = ref(false)
/** 书库搜索词、来源视角与组织筛选（状态 / 合集 / 标签）。 */
const searchQuery = ref('')
const libraryTab = ref<'all' | 'local' | 'cloud'>('all')
const stateFilter = ref<'all' | ReadingState>('all')
const collectionFilter = ref('')
const tagFilter = ref('')
const editingBook = ref<BookRecord | null>(null)
const batchDropNotice = ref('')

const STATE_FILTERS: Array<'all' | ReadingState> = ['all', 'reading', 'unread', 'finished', 'archived']
const SORT_KEYS: LibrarySortKey[] = ['recent', 'progress', 'addedAt', 'title', 'author', 'rating']

const filteredLocalBooks = computed<BookRecord[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const filtered = library.displayBooks.filter((b) => {
    const meta = bookMeta.getMeta(b.id)
    const prog = localProgress.value[b.id] ?? 0
    if (stateFilter.value !== 'all' && bookMeta.effectiveState(b.id, prog) !== stateFilter.value) {
      return false
    }
    if (collectionFilter.value && !meta.collections.includes(collectionFilter.value)) {
      return false
    }
    if (tagFilter.value && !meta.tags.includes(tagFilter.value)) {
      return false
    }
    if (!q) return true
    const title = bookMeta.effectiveTitle(b).toLowerCase()
    const author = bookMeta.effectiveAuthor(b).toLowerCase()
    const tagHit = meta.tags.some((t) => t.toLowerCase().includes(q))
    const colHit = meta.collections.some((c) => c.toLowerCase().includes(q))
    return title.includes(q) || author.includes(q) || tagHit || colHit
  })

  const key = bookMeta.sortBy
  return [...filtered].sort((a, b) => {
    const ma = bookMeta.getMeta(a.id)
    const mb = bookMeta.getMeta(b.id)
    const pa = localProgress.value[a.id] ?? 0
    const pb = localProgress.value[b.id] ?? 0
    switch (key) {
      case 'recent': {
        const ta = ma.lastOpenedAt ?? (Date.parse(a.addedAt) || 0)
        const tb = mb.lastOpenedAt ?? (Date.parse(b.addedAt) || 0)
        return tb - ta
      }
      case 'progress':
        return pb - pa
      case 'addedAt':
        return (Date.parse(b.addedAt) || 0) - (Date.parse(a.addedAt) || 0)
      case 'title':
        return bookMeta.effectiveTitle(a).localeCompare(bookMeta.effectiveTitle(b))
      case 'author':
        return bookMeta.effectiveAuthor(a).localeCompare(bookMeta.effectiveAuthor(b))
      case 'rating':
        return (mb.rating ?? 0) - (ma.rating ?? 0)
      default:
        return 0
    }
  })
})

function saveBookMeta(patch: Partial<BookOrgMeta>): void {
  const target = editingBook.value
  if (!target) return
  const cloud = library.cloudBooks.find(
    (c) => normalizeContentHash(c.contentHash) === normalizeContentHash(target.contentHash),
  )
  bookMeta.updateMeta(target, patch, cloud?.id ?? null)
}

/** 最近在读的一本书（阅读进度在 1%..99% 优先，否则取任意 > 0% 的第一本）。 */
const continueReadingBook = computed<BookRecord | null>(() => {
  const withProgress = library.displayBooks.filter((b) => (localProgress.value[b.id] ?? 0) > 0)
  if (withProgress.length === 0) return null
  const inProgress = withProgress.find((b) => {
    const p = localProgress.value[b.id] ?? 0
    return p > 0 && p < 100
  })
  return inProgress ?? withProgress[0] ?? null
})

/**
 * ★ 批量上传的实时文案（按钮上直接显示"传到第几本 + 百分之多少"）。
 *
 * 之前只有 `:disabled="bulkUploading"`：按钮变灰、没有文字变化、
 * 没有百分比 —— 用户完全无法判断是在传、在卡住，还是已经失败。
 */
const bulkProgress = computed(() => {
  if (!library.uploadRunning) return null
  const tasks = library.uploadTasks
  const active = tasks.find((t) => t.state === 'uploading' || t.state === 'preparing')
  const index = tasks.filter((t) => t.state !== 'pending').length
  const percent =
    active && active.total > 0 ? Math.min(100, Math.round((active.loaded / active.total) * 100)) : 0
  return { index, total: tasks.length, percent }
})

/** 桌面端才有原生文件对话框（Go 侧 Dialog）。Web 只有 <input type=file>。 */
const canUseNativeDialog = computed(() => platform.capabilities.includes('files.dialog'))
/** 有没有"本机书库"（Go 侧持久化）。Web 模式没有，所以不显示"导入到书库"。 */
const hasLocalLibrary = computed(() => platform.capabilities.includes('library.local'))
/** 能力位探测：没有本地书库时**隐藏下载入口**（只读展示云端列表）。 */
const canDownloadToLocal = computed(() => hasLocalLibrary.value)

/** 本地书是否已在云端（按归一化 contentHash 匹配，因为两边 id 空间不同）。 */
const cloudHashSet = computed(() => new Set(library.cloudBooks.map((b) => normalizeContentHash(b.contentHash))))

/** 本次会话刚下载成功的云端条目 id（用于显示"已下载并入库"）。 */
const cloudDownloadedIds = ref<Set<string>>(new Set())

/** 云端书的展示状态：刚下载 / 本地已有 / 仅云端。 */
function cloudStatusOf(cloudBook: BookRecord): 'downloaded' | 'local' | 'remote' {
  if (cloudDownloadedIds.value.has(cloudBook.id)) return 'downloaded'
  return library.localHasHash(cloudBook.contentHash) ? 'local' : 'remote'
}

function localBookInCloud(book: BookRecord): boolean {
  return cloudHashSet.value.has(normalizeContentHash(book.contentHash))
}

/** 云端条目对应的本地书（用于"补传"：云端有元数据但没文件）。 */
function localBookForCloud(cloudBook: BookRecord): BookRecord | null {
  return library.localBookByHash(cloudBook.contentHash)
}

/** 下载进度百分比（字节）。 */
function downloadPercent(cloudBook: BookRecord): number {
  const p = library.downloadProgress
  if (!p || p.bookId !== cloudBook.id) return 0
  const total = p.total > 0 ? p.total : cloudBook.sizeBytes
  if (!total) return 0
  return Math.min(100, Math.round((p.loaded / total) * 100))
}

/** 某本书的上传进度百分比（卡片按钮上的小进度）。 */
function uploadPercentOf(bookId: string): number | null {
  const task = library.uploadTasks.find((t) => t.bookId === bookId)
  if (!task) return null
  if (task.state === 'done' || task.state === 'skipped') return 100
  if (task.total <= 0) return null
  return Math.min(100, Math.round((task.loaded / task.total) * 100))
}

/**
 * ★ 还有多少本地书没在云端（工具栏"上传到云端"按钮上的计数）。
 *
 * 判据与 store 一致：**云端条目必须真的有文件**才算上传完成，
 * 否则失败的上传会被算成"已完成"，用户永远看不到重传入口。
 */
const pendingUploadCount = computed(() => {
  const done = new Set(
    library.cloudBooks.filter((b) => hasCloudFile(b)).map((b) => normalizeContentHash(b.contentHash)),
  )
  return library.displayBooks.filter((b) => !done.has(normalizeContentHash(b.contentHash))).length
})

/** 云端错误用结构化 code -> i18n 文案（store 不依赖 i18n）。 */
const cloudErrorText = computed<string | null>(() => {
  const err = library.cloudError
  if (!err) return null
  if (err.code === 'hash-mismatch') return t('library.cloudHashMismatch')
  if (err.code === 'need-login') return t('library.cloudNeedLogin')
  if (err.code === 'no-file') return t('library.cloudNoFile')
  return t('library.cloudFailed', { msg: err.message ?? '' })
})

async function handleUpload(book: BookRecord): Promise<void> {
  localError.value = null
  // 未登录：把用户送到登录弹窗，而不是静默失败（入口必须一直看得见）。
  if (!auth.isAuthenticated) {
    openAuthModal()
    return
  }
  // 失败原因由 store 写进 cloudError，并在云端区块就地展示。
  await library.uploadToCloud(book)
}

/** 工具栏的批量上传：把本地书一本本传到云端。 */
async function handleUploadAll(): Promise<void> {
  if (!auth.isAuthenticated) {
    openAuthModal()
    return
  }
  bulkUploading.value = true
  try {
    await library.uploadAllToCloud()
  } finally {
    bulkUploading.value = false
  }
}

async function onDownloadCloud(cloudBook: BookRecord): Promise<void> {
  const record = await library.downloadCloud(cloudBook.id)
  if (!record) return
  cloudDownloadedIds.value = new Set([...cloudDownloadedIds.value, cloudBook.id])
  refreshLocalProgress()
}

function refreshLocalProgress(): void {
  localProgress.value = progressSnapshot()
}

onMounted(() => {
  void library.refresh()
  refreshLocalProgress()
  // 未登录时 store 内部直接返回，零请求（UI 显示 cloudNeedLogin）。
  void library.refreshCloud()
})

async function onImport(): Promise<void> {
  await library.importBook()
  refreshLocalProgress()
}

function pickLocalFile(): void {
  localError.value = null
  fileInputRef.value?.click()
}

/**
 * ★ 打开本地文件（本地优先的关键路径）。
 *
 * 字节只留在内存里（bookSession），**不需要任何后端**就能开始阅读。
 * id 用与 Go 侧一致的 content id，所以进度 key 和"导入书库后"完全一样：
 * 先直接打开读过、之后再导入，仍然能续读。
 *
 * ★ 这条路径上的书**也要出现在书库网格里**：否则用户在这条路径上
 *   完全看不到"上传到云端"的入口（这正是"客户端找不到书籍上传 UI"的一半原因）。
 */
async function openFile(file: File): Promise<void> {
  localError.value = null
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    if (bytes.byteLength === 0) throw new Error('文件是空的')
    // ★ TXT 不再在这里转 EPUB：读取时统一由 reader/format.ts 处理。
    //   这里保留原始字节，id = sha256(原始文件) 与"导入到书库"的 Go 侧 id 完全一致，
    //   这样"直接打开"与"导入书库"读到的是同一本 TXT，进度/续读命中同一条记录。
    const id = await contentId(bytes)
    const payload = rememberLocalFile({ id, name: file.name, bytes, sizeBytes: bytes.byteLength })
    library.registerSessionBook(payload.book)
    await router.push(`/reader/${id}`)
  } catch (error) {
    localError.value = error instanceof Error ? error.message : String(error)
  }
}

async function onFileInput(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  // 先清空 value：否则连续选同一个文件不会再触发 change。
  input.value = ''
  if (file) await openFile(file)
}

function onDragEnter(event: DragEvent): void {
  if (!event.dataTransfer?.types?.includes('Files')) return
  dragDepth += 1
  dragActive.value = true
}

function onDragOver(event: DragEvent): void {
  if (event.dataTransfer) {
    event.dataTransfer.dropEffect = 'copy'
  }
  dragActive.value = true
}

function onDragLeave(): void {
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) {
    dragActive.value = false
  }
}

async function onDrop(event: DragEvent): Promise<void> {
  dragDepth = 0
  dragActive.value = false
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (files.length === 0) return
  if (files.length === 1) {
    localError.value = null
    try {
      const record = await library.importDroppedFile(files[0]!)
      if (record) {
        refreshLocalProgress()
        await router.push(`/reader/${record.id}`)
      }
    } catch (error) {
      localError.value = error instanceof Error ? error.message : String(error)
    }
    return
  }
  localError.value = null
  batchDropNotice.value = ''
  let imported = 0
  for (const file of files) {
    try {
      const record = await library.importDroppedFile(file)
      if (record) imported += 1
    } catch {
      // 单本失败跳过，不阻断批量导入
    }
  }
  if (imported > 0) {
    refreshLocalProgress()
    batchDropNotice.value = t('library.batchDropDone', { n: imported })
    setTimeout(() => {
      batchDropNotice.value = ''
    }, 4000)
  }
}

function readingProgress(book: BookRecord): number {
  return localProgress.value[book.id] ?? 0
}

/** 错误提示不阻塞 UI：书库为空时仍然要显示空态，而不是白屏或红屏。 */
const notice = computed(() => library.error ?? localError.value)
</script>

<template>
  <section
    data-testid="library"
    :data-orientation="viewport.orientation"
    class="relative mx-auto w-full max-w-6xl px-4 py-6 sm:px-6 sm:py-8"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent="onDragOver"
    @dragleave.prevent="onDragLeave"
    @drop.prevent="onDrop"
  >
    <!-- 拖拽入库全屏悬浮提示层（避免子元素触发闪烁，明确告知永久入库 + 自动同步） -->
    <Transition name="t-fade">
      <div
        v-if="dragActive"
        data-testid="library-drop-overlay"
        class="pointer-events-none fixed inset-0 z-50 flex items-center justify-center bg-black/35 p-6 backdrop-blur-[2px]"
      >
        <div class="flex max-w-md flex-col items-center gap-2 rounded-2xl border-2 border-dashed border-[var(--color-accent)] bg-[var(--color-surface-raised)]/95 px-8 py-8 text-center shadow-2xl">
          <CloudUpload class="h-10 w-10 text-[var(--color-accent)]" aria-hidden="true" />
          <p class="text-base font-semibold text-[var(--color-text-primary)]">
            {{ t('library.dropOverlayTitle') }}
          </p>
          <p class="text-xs text-[var(--color-text-secondary)]">
            {{ t('library.dropOverlayHint') }}
          </p>
        </div>
      </div>
    </Transition>
    <div class="mb-5 flex flex-wrap items-center justify-between gap-3">
      <div class="min-w-0">
        <h1 class="text-lg font-semibold sm:text-xl">{{ t('library.title') }}</h1>
        <p v-if="!library.isEmpty" class="mt-1 text-sm text-[var(--color-text-secondary)]">
          {{ t('library.count', { n: library.count }) }}
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button
          data-testid="open-local"
          type="button"
          class="rounded-lg border border-[var(--color-border-subtle)] px-3 py-2 text-sm hover:bg-[var(--color-surface-sunken)]"
          @click="pickLocalFile"
        >
          {{ t('library.localOpen') }}
        </button>
        <button
          v-if="canUseNativeDialog && hasLocalLibrary"
          data-testid="import-book"
          type="button"
          class="rounded-lg bg-[var(--color-accent)] px-4 py-2 text-sm font-medium text-[var(--color-accent-contrast)] transition-opacity hover:opacity-90 disabled:opacity-50"
          :disabled="library.loading"
          @click="onImport"
        >
          {{ library.loading ? t('library.importing') : t('library.import') }}
        </button>
        <!--
          ★ 显式的"上传到云端"入口。
          原来上传只能靠书卡上那个 ☁️ emoji，用户根本找不到；
          这里给出带文字、带待传数量的主入口。
        -->
        <button
          v-if="library.displayBooks.length > 0"
          data-testid="cloud-upload-all"
          type="button"
          class="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg border border-[var(--color-accent)] px-3 py-2 text-sm text-[var(--color-accent)] transition hover:bg-[var(--color-surface-sunken)] disabled:opacity-70"
          :disabled="bulkUploading"
          :title="auth.isAuthenticated ? t('library.cloudUpload') : t('library.cloudNeedLogin')"
          @click="handleUploadAll"
        >
          <span
            v-if="bulkUploading"
            data-testid="cloud-upload-spinner"
            aria-hidden="true"
            class="inline-block h-3 w-3 animate-spin rounded-full border-2 border-current border-t-transparent"
          />
          <CloudUpload v-else aria-hidden="true" class="h-3.5 w-3.5" />
          <span v-if="bulkProgress" data-testid="cloud-upload-progress">
            {{ t('library.cloudUploadingProgress', { index: bulkProgress.index, total: bulkProgress.total, percent: bulkProgress.percent }) }}
          </span>
          <span v-else>{{ t('library.cloudUpload') }}</span>
          <span
            v-if="pendingUploadCount > 0 && !bulkProgress"
            data-testid="cloud-upload-pending"
            class="rounded-full bg-[var(--color-accent)] px-1.5 text-[11px] font-semibold text-[var(--color-accent-contrast)]"
          >
            {{ pendingUploadCount }}
          </span>
        </button>
      </div>
    </div>

    <!--
      ★ 云端同步面板：上传队列（进度 / 速度 / 剩余时间 / 取消 / 重试 / 失败原因）。
      放在工具栏正下方 ⇒ 进度与错误**不用滚到页面底部**就能看到。
    -->
    <CloudSyncPanel />

    <!--
      ★ 云端同步说明 + 登录入口：仅未登录时展示，已登录后隐藏以释放首屏空间。
    -->
    <div
      v-if="!auth.isAuthenticated"
      data-testid="cloud-entry-hint"
      class="mb-5 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-4 py-3 text-sm text-[var(--color-text-secondary)]"
    >
      <span>{{ t('library.cloudEntryHint') }}</span>
      <button
        data-testid="cloud-entry-login"
        type="button"
        class="rounded-lg border border-[var(--color-border-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--color-accent)] hover:bg-[var(--color-surface-sunken)]"
        @click="openAuthModal"
      >
        {{ t('auth.login') }}
      </button>
    </div>

    <!-- 继续阅读快捷横条（有在读书籍且未在搜索时显示） -->
    <div
      v-if="continueReadingBook && !searchQuery.trim() && libraryTab !== 'cloud'"
      data-testid="continue-reading-banner"
      class="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-4 py-3 shadow-xs"
    >
      <div class="flex min-w-0 flex-1 items-center gap-3">
        <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-accent)]/12 text-[var(--color-accent)]">
          <BookOpen aria-hidden="true" class="h-5 w-5" />
        </div>
        <div class="min-w-0 flex-1">
          <p class="text-[11px] font-medium text-[var(--color-text-tertiary)]">
            {{ t('library.continueReading') }}
          </p>
          <p class="truncate text-sm font-semibold text-[var(--color-text-primary)]">
            {{ continueReadingBook.title }}
          </p>
          <div class="mt-1 flex items-center gap-2">
            <div class="h-1.5 max-w-[180px] flex-1 overflow-hidden rounded-full bg-[var(--color-surface-sunken)]">
              <div
                class="h-full w-full origin-left rounded-full bg-[var(--color-accent)]"
                :style="{ transform: `scaleX(${Math.min(100, Math.max(0, readingProgress(continueReadingBook))) / 100})` }"
              />
            </div>
            <span class="text-xs font-medium tabular-nums text-[var(--color-text-secondary)]">
              {{ t('library.progress', { n: readingProgress(continueReadingBook) }) }}
            </span>
          </div>
        </div>
      </div>
      <RouterLink
        :to="`/reader/${continueReadingBook.id}`"
        class="hpf-press hpf-focus inline-flex min-h-[38px] shrink-0 items-center rounded-lg bg-[var(--color-accent)] px-4 text-xs font-medium text-[var(--color-accent-contrast)] transition hover:opacity-90"
      >
        {{ t('library.continueReading') }}
      </RouterLink>
    </div>

    <!-- 视角切换（全部 / 本地 / 云端）+ 书库搜索框 -->
    <div
      v-if="library.displayBooks.length > 0 || library.cloudBooks.length > 0"
      class="mb-4 flex flex-wrap items-center justify-between gap-2.5"
    >
      <div class="inline-flex rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5 text-xs">
        <button
          type="button"
          :class="[
            'rounded-md px-3 py-1.5 font-medium transition',
            libraryTab === 'all'
              ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
              : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
          ]"
          @click="libraryTab = 'all'"
        >
          {{ t('library.tabAll') }}
        </button>
        <button
          type="button"
          :class="[
            'rounded-md px-3 py-1.5 font-medium transition',
            libraryTab === 'local'
              ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
              : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
          ]"
          @click="libraryTab = 'local'"
        >
          {{ t('library.tabLocal') }} ({{ library.displayBooks.length }})
        </button>
        <button
          type="button"
          :class="[
            'rounded-md px-3 py-1.5 font-medium transition',
            libraryTab === 'cloud'
              ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
              : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
          ]"
          @click="libraryTab = 'cloud'"
        >
          {{ t('library.tabCloud') }}<span v-if="auth.isAuthenticated"> ({{ library.cloudCount }})</span>
        </button>
      </div>

      <div class="flex w-full items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-3 py-1.5 text-xs transition focus-within:border-[var(--color-accent)] sm:w-60">
        <Search aria-hidden="true" class="h-3.5 w-3.5 shrink-0 text-[var(--color-text-tertiary)]" />
        <input
          v-model="searchQuery"
          type="text"
          data-testid="library-search-input"
          :placeholder="t('library.searchPlaceholder')"
          class="min-w-0 flex-1 bg-transparent text-xs text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:outline-none"
        >
        <button
          v-if="searchQuery"
          type="button"
          class="text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]"
          @click="searchQuery = ''"
        >
          <X aria-hidden="true" class="h-3.5 w-3.5" />
        </button>
      </div>
    </div>

    <!-- 书库组织条：状态筛选 / 书架 / 标签 / 排序 / 网格列表切换 -->
    <div
      v-if="libraryTab !== 'cloud' && library.displayBooks.length > 0"
      data-testid="library-org-bar"
      class="mb-4 flex flex-wrap items-center justify-between gap-2 text-xs"
    >
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="st in STATE_FILTERS"
          :key="st"
          type="button"
          class="rounded-full px-2.5 py-1 text-[11px] font-medium transition"
          :class="
            stateFilter === st
              ? 'bg-[var(--color-accent)] text-[var(--color-accent-contrast)]'
              : 'bg-[var(--color-surface-sunken)] text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]'
          "
          @click="stateFilter = st"
        >
          {{ st === 'all' ? t('library.stateAll') : t(`library.state_${st}`) }}
        </button>

        <select
          v-if="bookMeta.allCollections.length > 0"
          v-model="collectionFilter"
          data-testid="library-collection-filter"
          class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2 py-1 text-[11px] text-[var(--color-text-primary)] outline-none"
        >
          <option value="">{{ t('library.allCollections') }}</option>
          <option v-for="c in bookMeta.allCollections" :key="c" :value="c">{{ c }}</option>
        </select>

        <select
          v-if="bookMeta.allTags.length > 0"
          v-model="tagFilter"
          data-testid="library-tag-filter"
          class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2 py-1 text-[11px] text-[var(--color-text-primary)] outline-none"
        >
          <option value="">{{ t('library.allTags') }}</option>
          <option v-for="tag in bookMeta.allTags" :key="tag" :value="tag">#{{ tag }}</option>
        </select>
      </div>

      <div class="flex items-center gap-1.5">
        <select
          :value="bookMeta.sortBy"
          data-testid="library-sort-select"
          class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2 py-1 text-[11px] text-[var(--color-text-primary)] outline-none"
          @change="bookMeta.setSortBy(($event.target as HTMLSelectElement).value as LibrarySortKey)"
        >
          <option v-for="k in SORT_KEYS" :key="k" :value="k">
            {{ t(`library.sort_${k}`) }}
          </option>
        </select>

        <div class="inline-flex rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-0.5">
          <button
            type="button"
            data-testid="library-view-grid"
            class="rounded p-1 transition"
            :class="bookMeta.viewMode === 'grid' ? 'bg-[var(--color-accent)] text-[var(--color-accent-contrast)]' : 'text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]'"
            :title="t('library.viewGrid')"
            @click="bookMeta.setViewMode('grid')"
          >
            <LayoutGrid aria-hidden="true" class="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            data-testid="library-view-list"
            class="rounded p-1 transition"
            :class="bookMeta.viewMode === 'list' ? 'bg-[var(--color-accent)] text-[var(--color-accent-contrast)]' : 'text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]'"
            :title="t('library.viewList')"
            @click="bookMeta.setViewMode('list')"
          >
            <List aria-hidden="true" class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </div>

    <p
      v-if="batchDropNotice"
      class="mb-4 rounded-lg border border-[var(--color-accent)]/30 bg-[var(--color-accent)]/10 px-4 py-2 text-xs text-[var(--color-accent)]"
    >
      {{ batchDropNotice }}
    </p>

    <!-- 隐藏的原生文件选择器：所有平台都能用，不依赖 Wails 桥 -->
    <input
      ref="fileInputRef"
      data-testid="local-file-input"
      type="file"
      accept=".epub,.mobi,.azw3,.fb2,.cbz,.pdf,.txt,application/epub+zip"
      class="hidden"
      @change="onFileInput"
    >

    <p
      v-if="notice"
      data-testid="library-notice"
      class="mb-4 rounded-lg border border-warning/70 bg-warning/15 px-4 py-3 text-sm text-warning-fg"
    >
      {{ notice }}
    </p>

    <p
      v-if="!hasLocalLibrary"
      data-testid="library-local-mode"
      class="mb-4 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-4 py-3 text-sm text-[var(--color-text-secondary)]"
    >
      {{ t('library.noBackend') }}
    </p>

    <!-- 本地书库区块 -->
    <template v-if="libraryTab !== 'cloud'">
      <!-- 空态：无后端时这里仍然是"可用的空书库"，不是错误页 -->
      <div
        v-if="library.displayBooks.length === 0"
        data-testid="library-empty"
        class="hpf-rise-in flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-5 py-12 text-center sm:py-16"
        :class="dragActive ? 'border-[var(--color-accent)] ring-2 ring-[var(--color-accent)]' : ''"
      >
        <p class="text-base font-medium">{{ t('library.empty') }}</p>
        <p class="mt-2 max-w-sm text-sm text-[var(--color-text-secondary)]">
          {{ t('library.emptyHint') }}
        </p>
        <p class="mt-1 text-xs text-[var(--color-text-secondary)]">{{ t('library.dropHint') }}</p>
        <div class="mt-6 flex flex-wrap items-center justify-center gap-3">
          <button
            type="button"
            class="rounded-lg bg-[var(--color-accent)] px-4 py-2 text-sm font-medium text-[var(--color-accent-contrast)]"
            @click="pickLocalFile"
          >
            {{ t('library.localOpen') }}
          </button>
          <RouterLink
            to="/reader/sample"
            class="rounded-lg border border-[var(--color-border-subtle)] px-4 py-2 text-sm"
          >
            {{ t('library.openSample') }}
          </RouterLink>
        </div>
      </div>

      <p
        v-else-if="filteredLocalBooks.length === 0"
        class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-4 py-10 text-center text-sm text-[var(--color-text-tertiary)]"
      >
        {{ t('library.searchEmpty') }}
      </p>

      <!-- 书库网格或列表视图 -->
      <div
        v-else-if="bookMeta.viewMode === 'grid'"
        class="grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4 lg:grid-cols-4 xl:grid-cols-5"
      >
        <BookCard
          v-for="(book, index) in filteredLocalBooks"
          :key="book.id"
          class="hpf-rise-in"
          :style="{ '--stagger': String(Math.min(index, 12)) }"
          :book="book"
          :display-title="bookMeta.effectiveTitle(book)"
          :display-author="bookMeta.effectiveAuthor(book)"
          :cover-url="bookMeta.getMeta(book.id).customCoverDataUrl"
          :tags="bookMeta.getMeta(book.id).tags"
          :rating="bookMeta.getMeta(book.id).rating"
          :progress="readingProgress(book)"
          :editable="true"
          :can-upload="true"
          :need-login="!auth.isAuthenticated"
          :in-cloud="localBookInCloud(book)"
          :uploading="library.uploadingId === book.id"
          :upload-percent="uploadPercentOf(book.id)"
          :removable="library.books.some((b) => b.id === book.id)"
          :session-only="!library.books.some((b) => b.id === book.id)"
          @edit="editingBook = book"
          @remove="library.removeBook(book.id)"
          @upload="handleUpload(book)"
        />
      </div>

      <div v-else class="space-y-2">
        <BookListRow
          v-for="book in filteredLocalBooks"
          :key="book.id"
          :book="book"
          :display-title="bookMeta.effectiveTitle(book)"
          :display-author="bookMeta.effectiveAuthor(book)"
          :cover-url="bookMeta.getMeta(book.id).customCoverDataUrl"
          :progress="readingProgress(book)"
          :reading-state="bookMeta.effectiveState(book.id, readingProgress(book))"
          :rating="bookMeta.getMeta(book.id).rating"
          :tags="bookMeta.getMeta(book.id).tags"
          :collections="bookMeta.getMeta(book.id).collections"
          :in-cloud="localBookInCloud(book)"
          :uploading="library.uploadingId === book.id"
          :removable="library.books.some((b) => b.id === book.id)"
          @edit="editingBook = book"
          @remove="library.removeBook(book.id)"
          @upload="handleUpload(book)"
        />
      </div>

      <BookMetaModal
        :open="editingBook !== null"
        :book="editingBook"
        :meta="editingBook ? bookMeta.getMeta(editingBook.id) : { tags: [], collections: [] }"
        :progress="editingBook ? readingProgress(editingBook) : 0"
        :existing-collections="bookMeta.allCollections"
        @close="editingBook = null"
        @save="saveBookMeta"
      />
    </template>

    <!-- ===== 云端书库（书籍文件同步，task-5）===== -->
    <section
      v-if="libraryTab !== 'local'"
      data-testid="cloud-library"
      :class="libraryTab === 'all' ? 'mt-10 border-t border-[var(--color-border-subtle)] pt-6' : 'mt-2'"
    >
      <div class="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <h2 class="text-base font-semibold">{{ t('library.cloudTitle') }}</h2>
          <p class="mt-1 text-sm text-[var(--color-text-secondary)]">{{ t('library.cloudDesc') }}</p>
          <p
            v-if="auth.isAuthenticated"
            data-testid="cloud-summary"
            class="mt-1 text-xs text-[var(--color-text-secondary)]"
          >
            {{ t('library.cloudSummary', { cloud: library.cloudCount, local: library.count }) }}
          </p>
        </div>
        <button
          v-if="auth.isAuthenticated"
          data-testid="cloud-refresh"
          type="button"
          class="rounded-lg border border-[var(--color-border-subtle)] px-3 py-2 text-sm hover:bg-[var(--color-surface-sunken)] disabled:opacity-50"
          :disabled="library.cloudLoading"
          @click="library.refreshCloud"
        >
          {{ t('library.cloudRefresh') }}
        </button>
      </div>

      <p
        v-if="!auth.isAuthenticated"
        data-testid="cloud-need-login"
        class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-4 py-3 text-sm text-[var(--color-text-secondary)]"
      >
        {{ t('library.cloudNeedLogin') }}
      </p>
      <template v-else>
        <p
          v-if="cloudErrorText"
          data-testid="cloud-error"
          class="mb-3 rounded-lg border border-warning/70 bg-warning/15 px-4 py-3 text-sm text-warning-fg"
        >
          {{ cloudErrorText }}
        </p>

        <p
          v-if="library.cloudBooks.length === 0"
          data-testid="cloud-empty"
          class="rounded-lg border border-dashed border-[var(--color-border-subtle)] px-4 py-6 text-center text-sm text-[var(--color-text-secondary)]"
        >
          {{ t('library.cloudEmpty') }}
        </p>

        <ul
          v-else
          class="divide-y divide-[var(--color-border-subtle)] rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]"
        >
          <li
            v-for="cloudBook in library.cloudBooks"
            :key="cloudBook.id"
            data-testid="cloud-book"
            :data-book-id="cloudBook.id"
            class="flex flex-wrap items-center justify-between gap-2 px-4 py-3"
          >
            <div class="min-w-0">
              <p class="truncate text-sm font-medium" :title="cloudBook.title">{{ cloudBook.title }}</p>
              <p class="mt-0.5 text-xs text-[var(--color-text-secondary)]">
                {{ cloudBook.author || '—' }} · {{ (cloudBook.format || 'epub').toUpperCase() }} ·
                {{ formatSize(cloudBook.sizeBytes) }}
              </p>
              <!--
                ★ 下载进度（就地显示）：下载大书时不再只有一个转圈的按钮。
              -->
              <p
                v-if="library.downloadingId === cloudBook.id && library.downloadProgress"
                data-testid="cloud-download-progress"
                class="mt-1 text-xs text-[var(--color-accent)]"
              >
                {{ t('library.cloudDownloadPercent', { percent: downloadPercent(cloudBook) }) }}
              </p>
            </div>
            <div class="flex items-center gap-2">
              <span
                v-if="cloudStatusOf(cloudBook) === 'downloaded'"
                data-testid="cloud-status-downloaded"
                class="text-xs text-[var(--color-accent)]"
              >
                {{ t('library.cloudDownloaded') }}
              </span>
              <span
                v-else-if="cloudStatusOf(cloudBook) === 'local'"
                data-testid="cloud-status-local"
                class="text-xs text-[var(--color-text-secondary)]"
              >
                {{ t('library.cloudInLocal') }}
              </span>
              <!--
                ★ 云端条目没有文件（只建了元数据 / 上传失败）时**不给下载按钮**：
                点了必然撞 404 "book file has not been uploaded yet"，
                与其让用户撞一堵墙，不如如实告诉他这条还没传完。
                ★ 但如果本地正好有同一份文件，就给一个"补传"入口 ——
                否则这条会永远卡在"文件未上传"状态。
              -->
              <template v-else-if="!hasCloudFile(cloudBook)">
                <span
                  data-testid="cloud-status-nofile"
                  class="text-xs text-warning-fg"
                >
                  {{ t('library.cloudNoFile') }}
                </span>
                <button
                  v-if="localBookForCloud(cloudBook)"
                  data-testid="cloud-reupload"
                  type="button"
                  class="rounded-md border border-[var(--color-accent)] px-2 py-1 text-xs text-[var(--color-accent)] hover:bg-[var(--color-surface-sunken)] disabled:opacity-50"
                  :disabled="library.uploadingId !== null"
                  @click="handleUpload(localBookForCloud(cloudBook)!)"
                >
                  {{ t('library.cloudReupload') }}
                </button>
              </template>
              <button
                v-else-if="canDownloadToLocal"
                data-testid="cloud-download"
                type="button"
                class="rounded-md bg-[var(--color-accent)] px-3 py-1.5 text-xs font-medium text-[var(--color-accent-contrast)] disabled:opacity-50"
                :disabled="library.downloadingId === cloudBook.id"
                @click="onDownloadCloud(cloudBook)"
              >
                {{ library.downloadingId === cloudBook.id ? t('library.cloudDownloading') : t('library.cloudDownload') }}
              </button>
              <!-- ★ 下载大书同样可能卡住：给一个明确的取消出口。 -->
              <button
                v-if="library.downloadingId === cloudBook.id"
                data-testid="cloud-download-cancel"
                type="button"
                class="rounded-md border border-[var(--color-border-subtle)] px-2 py-1 text-xs hover:bg-[var(--color-surface-sunken)]"
                @click="library.cancelDownload"
              >
                {{ t('library.cloudDownloadCancel') }}
              </button>
            </div>
          </li>
        </ul>
      </template>
    </section>

    <p class="mt-6 text-xs text-[var(--color-text-secondary)]">
      {{ canUseNativeDialog && hasLocalLibrary ? t('library.importHint') : t('library.localOpenHint') }}
    </p>
  </section>
</template>
