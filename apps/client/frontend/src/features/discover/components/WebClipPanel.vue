<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { BookOpen, CheckCircle2, Globe, Loader2, Plus, Rss, Sparkles, Trash2 } from 'lucide-vue-next'
import { getSyncRuntime } from '@/features/sync/runtime'
import { clipRssDigest, clipUrl, previewRss, type ClipBookResult, type RssFeedPreview } from '@/api/clip'
import { useAuthStore } from '@/stores/auth'
import { openAuthModal } from '@/features/auth/useAuthModal'
import { useLibraryStore } from '@/features/library/stores/libraryStore'
import { usePlatform } from '@/platform'

const FEEDS_STORAGE_KEY = 'hpf.clip.rssFeeds.v1'

interface SavedFeed {
  url: string
  title: string
}

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const library = useLibraryStore()
const platform = usePlatform()

const activeTab = ref<'url' | 'rss'>('url')

// ---- 单篇网页剪藏 ----
const articleUrl = ref('')
const customTitle = ref('')
const clipping = ref(false)
const clipError = ref<string | null>(null)
const lastClipped = ref<{ result: ClipBookResult; localBookId: string | null } | null>(null)

// ---- RSS 订阅 ----
const feedUrlInput = ref('')
const savedFeeds = ref<SavedFeed[]>(loadSavedFeeds())
const feedLoading = ref(false)
const feedError = ref<string | null>(null)
const activeFeed = ref<RssFeedPreview | null>(null)
const activeFeedUrl = ref('')
const clippingItemLink = ref<string | null>(null)
const bundlingDigest = ref(false)

const hasLocalLibrary = computed(() => platform.capabilities.includes('library.local'))

function loadSavedFeeds(): SavedFeed[] {
  try {
    const raw = localStorage.getItem(FEEDS_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed)
      ? parsed.filter((f): f is SavedFeed => typeof f?.url === 'string' && typeof f?.title === 'string')
      : []
  } catch {
    return []
  }
}

function persistFeeds(list: SavedFeed[]): void {
  savedFeeds.value = list
  try {
    localStorage.setItem(FEEDS_STORAGE_KEY, JSON.stringify(list))
  } catch {
    // 忽略存储限制
  }
}

function ensureLoggedIn(): boolean {
  if (auth.isAuthenticated) return true
  openAuthModal()
  return false
}

async function finishClippedBook(result: ClipBookResult): Promise<void> {
  await library.refreshCloud()
  let localBookId: string | null = null
  if (hasLocalLibrary.value) {
    const localRec = await library.downloadCloud(result.book.id)
    localBookId = localRec?.id ?? null
  }
  lastClipped.value = { result, localBookId }
}

async function handleClipUrl(): Promise<void> {
  const url = articleUrl.value.trim()
  if (!url || clipping.value) return
  if (!ensureLoggedIn()) return

  clipping.value = true
  clipError.value = null
  lastClipped.value = null
  try {
    const res = await clipUrl(getSyncRuntime().client, {
      url,
      title: customTitle.value.trim() || undefined,
    })
    await finishClippedBook(res)
    articleUrl.value = ''
    customTitle.value = ''
  } catch (err) {
    clipError.value = err instanceof Error ? err.message : String(err)
  } finally {
    clipping.value = false
  }
}

async function handleFetchFeed(targetUrl?: string): Promise<void> {
  const url = (targetUrl ?? feedUrlInput.value).trim()
  if (!url || feedLoading.value) return
  if (!ensureLoggedIn()) return

  feedLoading.value = true
  feedError.value = null
  try {
    const preview = await previewRss(getSyncRuntime().client, url)
    activeFeed.value = preview
    activeFeedUrl.value = url
    if (!savedFeeds.value.some((f) => f.url === url)) {
      persistFeeds([{ url, title: preview.title || url }, ...savedFeeds.value].slice(0, 30))
    }
    feedUrlInput.value = ''
  } catch (err) {
    feedError.value = err instanceof Error ? err.message : String(err)
  } finally {
    feedLoading.value = false
  }
}

function removeSavedFeed(url: string): void {
  persistFeeds(savedFeeds.value.filter((f) => f.url !== url))
  if (activeFeedUrl.value === url) {
    activeFeed.value = null
    activeFeedUrl.value = ''
  }
}

async function handleClipFeedItem(link: string, title?: string): Promise<void> {
  if (!ensureLoggedIn() || clippingItemLink.value) return
  clippingItemLink.value = link
  feedError.value = null
  try {
    const res = await clipUrl(getSyncRuntime().client, { url: link, title: title || undefined })
    await finishClippedBook(res)
  } catch (err) {
    feedError.value = err instanceof Error ? err.message : String(err)
  } finally {
    clippingItemLink.value = null
  }
}

async function handleBundleDigest(maxItems = 5): Promise<void> {
  if (!activeFeedUrl.value || bundlingDigest.value) return
  if (!ensureLoggedIn()) return
  bundlingDigest.value = true
  feedError.value = null
  try {
    const res = await clipRssDigest(getSyncRuntime().client, {
      feedUrl: activeFeedUrl.value,
      maxItems,
    })
    await finishClippedBook(res)
  } catch (err) {
    feedError.value = err instanceof Error ? err.message : String(err)
  } finally {
    bundlingDigest.value = false
  }
}

function openLastClipped(): void {
  if (!lastClipped.value) return
  const id = lastClipped.value.localBookId ?? lastClipped.value.result.book.id
  void router.push(`/reader/${id}`)
}
</script>

<template>
  <section
    data-testid="web-clip-panel"
    class="rounded-2xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-5 shadow-sm"
  >
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="flex items-center gap-2 text-base font-semibold text-[var(--color-text-primary)]">
          <Sparkles class="h-4 w-4 text-[var(--color-accent)]" aria-hidden="true" />
          <span>{{ t('clip.title') }}</span>
        </h2>
        <p class="mt-0.5 text-xs text-[var(--color-text-secondary)]">
          {{ t('clip.subtitle') }}
        </p>
      </div>

      <div class="inline-flex rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-1 text-xs">
        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-medium transition"
          :class="activeTab === 'url' ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm' : 'text-[var(--color-text-secondary)]'"
          @click="activeTab = 'url'"
        >
          <Globe class="h-3.5 w-3.5" aria-hidden="true" />
          <span>{{ t('clip.tabUrl') }}</span>
        </button>
        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 font-medium transition"
          :class="activeTab === 'rss' ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm' : 'text-[var(--color-text-secondary)]'"
          @click="activeTab = 'rss'"
        >
          <Rss class="h-3.5 w-3.5" aria-hidden="true" />
          <span>{{ t('clip.tabRss') }}</span>
        </button>
      </div>
    </div>

    <!-- 剪藏成功反馈条 -->
    <div
      v-if="lastClipped"
      data-testid="clip-success-banner"
      class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-success/30 bg-success/10 px-4 py-3 text-xs text-success-fg"
    >
      <div class="flex items-center gap-2 min-w-0">
        <CheckCircle2 class="h-4 w-4 shrink-0" aria-hidden="true" />
        <span class="truncate font-medium">
          {{ t('clip.savedSuccess', { title: lastClipped.result.book.title, chapters: lastClipped.result.chapterCount, images: lastClipped.result.imageCount }) }}
        </span>
      </div>
      <button
        type="button"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-lg bg-[var(--color-accent)] px-3 py-1.5 text-xs font-semibold text-white shadow-sm hover:opacity-90"
        @click="openLastClipped"
      >
        <BookOpen class="h-3.5 w-3.5" aria-hidden="true" />
        <span>{{ t('clip.readNow') }}</span>
      </button>
    </div>

    <!-- Tab 1: 网页 URL → EPUB -->
    <div v-if="activeTab === 'url'" class="space-y-3">
      <div class="flex flex-col gap-2 sm:flex-row">
        <input
          v-model="articleUrl"
          data-testid="clip-url-input"
          type="url"
          :placeholder="t('clip.urlPlaceholder')"
          class="min-w-0 flex-1 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3.5 py-2 text-sm text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:border-[var(--color-accent)] focus:outline-none"
          @keyup.enter="handleClipUrl"
        />
        <input
          v-model="customTitle"
          type="text"
          :placeholder="t('clip.titlePlaceholder')"
          class="w-full rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3.5 py-2 text-sm text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:border-[var(--color-accent)] focus:outline-none sm:w-52"
          @keyup.enter="handleClipUrl"
        />
        <button
          type="button"
          data-testid="clip-url-submit"
          class="inline-flex shrink-0 items-center justify-center gap-2 rounded-xl bg-[var(--color-accent)] px-4 py-2 text-sm font-semibold text-white shadow-sm transition hover:opacity-90 disabled:opacity-50"
          :disabled="clipping || !articleUrl.trim()"
          @click="handleClipUrl"
        >
          <Loader2 v-if="clipping" class="h-4 w-4 animate-spin" aria-hidden="true" />
          <span>{{ clipping ? t('clip.clipping') : t('clip.clipBtn') }}</span>
        </button>
      </div>
      <p v-if="clipError" class="text-xs text-danger-fg">{{ clipError }}</p>
    </div>

    <!-- Tab 2: RSS / Atom 订阅源 -->
    <div v-else class="space-y-4">
      <div class="flex flex-col gap-2 sm:flex-row">
        <input
          v-model="feedUrlInput"
          data-testid="clip-rss-input"
          type="url"
          :placeholder="t('clip.rssPlaceholder')"
          class="min-w-0 flex-1 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3.5 py-2 text-sm text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:border-[var(--color-accent)] focus:outline-none"
          @keyup.enter="handleFetchFeed()"
        />
        <button
          type="button"
          data-testid="clip-rss-fetch"
          class="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-xl bg-[var(--color-accent)] px-4 py-2 text-sm font-semibold text-white shadow-sm transition hover:opacity-90 disabled:opacity-50"
          :disabled="feedLoading || !feedUrlInput.trim()"
          @click="handleFetchFeed()"
        >
          <Loader2 v-if="feedLoading" class="h-4 w-4 animate-spin" aria-hidden="true" />
          <Plus v-else class="h-4 w-4" aria-hidden="true" />
          <span>{{ feedLoading ? t('clip.loadingFeed') : t('clip.addFeed') }}</span>
        </button>
      </div>

      <!-- 已保存的订阅源胶囊 -->
      <div v-if="savedFeeds.length > 0" class="flex flex-wrap gap-2">
        <div
          v-for="feed in savedFeeds"
          :key="feed.url"
          class="inline-flex items-center gap-1 rounded-full border px-2.5 py-1 text-xs transition"
          :class="activeFeedUrl === feed.url ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/10 text-[var(--color-accent)]' : 'border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] text-[var(--color-text-secondary)]'"
        >
          <button type="button" class="max-w-[22ch] truncate hover:underline" @click="handleFetchFeed(feed.url)">
            {{ feed.title }}
          </button>
          <button
            type="button"
            class="rounded-full p-0.5 opacity-60 hover:opacity-100"
            :title="t('clip.removeFeed')"
            @click="removeSavedFeed(feed.url)"
          >
            <Trash2 class="h-3 w-3" aria-hidden="true" />
          </button>
        </div>
      </div>

      <p v-if="feedError" class="text-xs text-danger-fg">{{ feedError }}</p>

      <!-- 当前订阅源文章列表 -->
      <div v-if="activeFeed" class="rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-3.5">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2 border-b border-[var(--color-border-subtle)] pb-2.5">
          <div class="min-w-0">
            <div class="truncate text-sm font-semibold text-[var(--color-text-primary)]">{{ activeFeed.title }}</div>
            <div v-if="activeFeed.description" class="truncate text-xs text-[var(--color-text-tertiary)]">{{ activeFeed.description }}</div>
          </div>
          <button
            type="button"
            class="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-[var(--color-accent)]/40 bg-[var(--color-accent)]/10 px-3 py-1.5 text-xs font-semibold text-[var(--color-accent)] transition hover:bg-[var(--color-accent)]/20 disabled:opacity-50"
            :disabled="bundlingDigest || activeFeed.items.length === 0"
            @click="handleBundleDigest(5)"
          >
            <Loader2 v-if="bundlingDigest" class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
            <span>{{ bundlingDigest ? t('clip.bundling') : t('clip.bundleLatest', { n: Math.min(5, activeFeed.items.length) }) }}</span>
          </button>
        </div>

        <div class="max-h-72 divide-y divide-[var(--color-border-subtle)] overflow-y-auto">
          <div
            v-for="item in activeFeed.items"
            :key="item.link"
            class="flex items-start justify-between gap-3 py-2.5 first:pt-0 last:pb-0"
          >
            <div class="min-w-0 flex-1">
              <div class="truncate text-sm font-medium text-[var(--color-text-primary)]">{{ item.title || item.link }}</div>
              <p v-if="item.summary" class="mt-0.5 line-clamp-2 text-xs text-[var(--color-text-secondary)]">
                {{ item.summary }}
              </p>
            </div>
            <button
              type="button"
              class="shrink-0 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2.5 py-1 text-xs font-medium text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)] disabled:opacity-50"
              :disabled="clippingItemLink === item.link"
              @click="handleClipFeedItem(item.link, item.title)"
            >
              {{ clippingItemLink === item.link ? t('clip.clipping') : t('clip.clipItem') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>
