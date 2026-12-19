<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDebounceFn } from '@vueuse/core'
import { useSettingsStore, type ReaderTheme } from '@/stores/settings'
import { useBookMetaStore } from '@/features/library/stores/bookMetaStore'
import { useSelectionTranslate } from '@/features/ai/composables/useSelectionTranslate'
import { useGlossary } from '@/features/ai/glossaryStore'
import TranslateBubble from '@/features/ai/components/TranslateBubble.vue'
import BookTranslatePanel from '@/features/ai/components/BookTranslatePanel.vue'
import GlossaryPanel from '@/features/ai/components/GlossaryPanel.vue'
import BilingualView from '@/features/ai/components/BilingualView.vue'
import RecapCard from '@/features/ask/components/RecapCard.vue'
import {
  DEFAULT_RECAP_IDLE_DAYS,
  getLastReadTime,
  recordBookReadTime,
  shouldAutoShowRecap,
  useRecap,
} from '@/features/ask/useRecap'
import { useTts } from '@/features/tts/useTts'
import TtsPlayer from '@/features/tts/components/TtsPlayer.vue'
import ReaderSettingsPopover from './components/ReaderSettingsPopover.vue'
import ReaderSearchPanel from './components/ReaderSearchPanel.vue'
import ReaderDrawer, { type DrawerTab } from './components/ReaderDrawer.vue'
import ReaderBookmarksPopover from './components/ReaderBookmarksPopover.vue'
import { useAnnotations, type AnnotationItem } from './annotationStore'
import { togglePanel } from './panelToggle'
import { matchesKey, normalizeKey, zoneDirection } from './pageTurnInput'
import { openCommandPalette, toggleCommandPalette } from '@/features/command-palette/commandRegistry'
import { useReadingSessionTracker } from '@/features/stats/readingStatsStore'
import { usePageTurnAnimation } from './usePageTurnAnimation'
import './pageTurnAnimations.css'
import { useApi } from '@/api'
import { usePlatform } from '@/platform'
import { cancelPageTurnCue, pageTurnCue } from '@/app/motion'
import { SAMPLE_BOOK_ID, getRememberedBook, isLocalOnlyBook, rememberBook } from './bookSession'
import { useFoliateEngine, type RelocateDetail } from './useFoliateEngine'
import { prepareBookFile } from './format'
import { COLUMN_GAP_PERCENT, MAX_INLINE_SIZE, maxMarginFor, useReaderLayout } from './useReaderLayout'
import { useReaderReflow, type ReflowGeometry } from './useReaderReflow'
import { bridgeSectionDocument, createWheelTurnHandler, type TapInfo } from './bridge'
import { anchorFromRange } from './coords'
import { buildReaderStyles, resolveReaderTokens } from './readerStyles'
import {
  cacheResolvedProgress,
  readLocalFraction,
  readLocalProgress,
  rememberProgress,
  resolveProgress,
  resolveReaderProgress,
  type RemoteProgress,
} from './progressStore'
import { useNavigationHistory, type NavSnapshot } from './useNavigationHistory'
import { createProgressSync, lookupServerBookId } from './progressSync'
import { getSyncEngine, getSyncRuntime } from '@/features/sync/runtime'
import ReaderToolbar from './components/ReaderToolbar.vue'
import ReaderBottomBar from './components/ReaderBottomBar.vue'
import QuoteCardModal from './components/QuoteCardModal.vue'
import type { FootnotePreview } from './footnotes'
import { hydrateOfflineDicts, lookupOfflineDict, type OfflineDictEntry } from './offlineDict'
import { ArrowLeft, ArrowRight, Cloud } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    bookId?: string
    paneId?: 'left' | 'right'
    isSplit?: boolean
    isActive?: boolean
    canSplit?: boolean
    showWindowControls?: boolean
    readOnlyProgress?: boolean
  }>(),
  {
    bookId: '',
    paneId: 'left',
    isSplit: false,
    isActive: true,
    canSplit: false,
    showWindowControls: true,
    readOnlyProgress: false,
  },
)

const emit = defineEmits<{
  activate: []
  'toggle-split': []
  'swap-split': []
  'close-split': []
  'focus-pane': [pane: 'left' | 'right']
  'tts-started': []
}>()

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const platform = usePlatform()
const settings = useSettingsStore()
const bookMeta = useBookMetaStore()

/** 把引擎抛出的错误映射成用户可读文案：DRM / 不支持的格式走专用提示，其余保留原始信息。 */
function readerErrorMessage(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  const low = message.toLowerCase()
  if (/(encrypted|encryption|drm)/.test(low)) return t('reader.encrypted')
  if (/(file type not supported|not supported)/.test(low)) return t('reader.unsupported')
  return message
}

/** 当前书的格式（用于"仅 EPUB"才开放的功能降级提示，如整书翻译）。 */
const bookFormat = ref<string>('epub')

/**
 * ★ 阅读面的实测尺寸（不是窗口尺寸）。
 *
 * 排版要按**正文实际能用的宽度**算：宽屏下目录侧栏常驻会吃掉 256px，
 * 窄屏下还有页边距。用 window.innerWidth 决定"两栏还是单栏"会把两条
 * 400px 的窄栏塞给人读（这是改造前真实存在的判断错误）。
 *
 * 尺寸由 useReaderReflow 的 ResizeObserver 观测后回填（见 onSize）。
 */
const surfaceSize = ref({ width: 0, height: 0 })
const layout = useReaderLayout(surfaceSize)

const bookId = computed(() => props.bookId || String(route.params['bookId'] ?? ''))
const isSample = computed(() => bookId.value === SAMPLE_BOOK_ID)

// 防挂机有效阅读时长统计（后台暂停 + 60s 无交互暂停）。
const readingTracker = useReadingSessionTracker({
  getBookId: () => bookId.value,
  isActive: () => props.isActive && !loading.value,
})

/**
 * ★ 进度该写到哪（本地优先的核心判断）。
 *
 *   - 桌面（capabilities 含 `library.local`）：**总是**走 platform —— 那边的"platform"
 *     就是本机 Go 书库，写进去是落本地文件，离线完全可用。
 *   - Web/服务端模式：只有"服务端确实有这本书"时才联网。示例书和直接打开的本地文件
 *     服务端不存在，此时传 `undefined`，progressStore 退化为纯 localStorage ——
 *     于是本地优先的书在 Web 模式下是**零网络请求**，不会制造 404 噪音。
 */
const progressBackend = computed(() => {
  const platformHasLocalLibrary = platform.capabilities.includes('library.local')
  if (platformHasLocalLibrary) return platform
  const localOnly = isSample.value || isLocalOnlyBook(bookId.value)
  return localOnly ? undefined : platform
})

const hostRef = useTemplateRef<HTMLElement>('hostRef')
/**
 * 阅读器根盒：状态栏"光标靠近顶部"的监听挂在这里（工具栏收起后自身不可命中），
 * 也用它缓存根盒顶边（viewTop）。
 */
const rootRef = useTemplateRef<HTMLElement>('rootRef')
const loading = ref(true)
const failed = ref<string | null>(null)
const toc = shallowRef<{ label: string; target: string | number }[]>([])
const progress = ref(0)
const chapterLabel = ref('')
// ★ 目录现在**默认收起**：改造前宽屏（tocMode === 'sidebar'）会直接展开，
//   结果"一调整窗口就又弹出来"，小屏幕上尤其挡正文。现在开合完全由用户决定。
const tocOpen = ref(false)
const drawerTab = ref<DrawerTab>('toc')
/** 侧栏 / 弹窗面板状态 */

/** AI 面板开关（互斥：同时只开一个，避免叠在一起看不清）。 */
const aiPanelOpen = ref(false)
const glossaryOpen = ref(false)
const typographyOpen = ref(false)
const bilingualOpen = ref(false)
const ttsOpen = ref(false)
const searchOpen = ref(false)
const bookmarksOpen = ref(false)
const currentCfi = ref('')
const currentExcerpt = ref('')
const currentChapterIndex = ref(0)
const currentFraction = ref(0)
const bookTitle = ref('')
const bookAuthor = ref('')
const footnotePreview = ref<FootnotePreview | null>(null)
const quoteCardOpen = ref(false)
const quoteCardText = ref('')
const offlineDictHits = ref<OfflineDictEntry[]>([])
let dictLookupSeq = 0

/** 全屏状态 */
const isFullscreen = ref(false)
let cleanupFullscreenWatcher: (() => void) | undefined
let unbindHostWheel: (() => void) | undefined

function focusReadingArea(): void {
  try {
    if (currentDoc?.defaultView) {
      currentDoc.defaultView.focus()
      return
    }
  } catch {
    // 跨域或未就绪防护
  }
  hostRef.value?.focus()
}

async function toggleFullscreen(): Promise<void> {
  try {
    if (platform.window?.toggleFullscreen) {
      await platform.window.toggleFullscreen()
    }
    if (platform.window?.isFullscreen) {
      isFullscreen.value = await platform.window.isFullscreen()
    } else {
      isFullscreen.value = !isFullscreen.value
    }
  } catch {
    isFullscreen.value = !isFullscreen.value
  }
}

const api = useApi()

/**
 * ★ task-4：同步引擎只对"服务端也有的书"生效。
 *
 * 桌面本机书库（`library.local`）、内置示例书、直接拖进来的本地文件 —— 这些书服务端
 * 根本没有，拿它们去同步只会制造噪音。所以 `syncBookEligible` 为 false 时：
 *   - 进度：`getEngine()` 返回 undefined → 节流器直接跳过，零网络请求；
 *   - 标注：走旧的 REST 兜底路径（未登录语义）。
 */
const syncBookEligible = computed(() => !isSample.value && !isLocalOnlyBook(bookId.value))

/** 惰性取引擎：服务器地址变更后 runtime 会重建，缓存实例会踩到旧会话。 */
function resolveEngine() {
  if (!syncBookEligible.value) return undefined
  if (contentHashKnown && !isHexHash(contentHash)) return undefined
  return getSyncEngine()
}

/** 只有 hex 哈希（sha256 的前 16 位 / 全 64 位）才可能与云端 contentHash 对上。 */
function isHexHash(value: string | null): boolean {
  return typeof value === 'string' && /^[0-9a-f]{16,64}$/i.test(value)
}

/** 已登录才推/拉：未登录时阅读器是纯本地的（与 task-12 行为一致）。 */
function isLoggedIn(): boolean {
  try {
    return getSyncRuntime().session.accessToken !== null
  } catch {
    return false
  }
}

const annotations = useAnnotations(() => bookId.value, () => api, {
  getEngine: resolveEngine,
  isLoggedIn,
})

/**
 * ★ task-4：进度入队的节流器。
 *
 * 位置变化非常频繁（滚动/翻页每帧都可能触发 relocate），所以：
 *   - 本地 localStorage 仍然**每次都写**（同步、廉价、保证秒开）；
 *   - 云端入队按「≥2s 或进度变化 ≥0.5%」节流；用户显式跳转立即入队。
 *
 * 映射不到 server bookId（书还没上传到云端）时它自己会跳过 —— 不伪造 id。
 */
const progressSync = createProgressSync({
  getContentHash: () => contentHash,
  getEngine: resolveEngine,
  isLoggedIn,
})

/**
 * ★ 统一的"跳转到某位置"入口：目录 / 书签 / 搜索 / 章节 / 结果列表都走它。
 *
 * 下一处 relocate 会被标记成**用户显式跳转**：节流器立即入队，并且如果位置真的
 * 往后退，会带上 `explicitRewind: true`（服务端"允许回退且不覆盖历史最远"的信号）。
 * 自然翻页走 engine.next()/prev()，不经过这里 —— 于是不会误标。
 */
const navHistory = useNavigationHistory()

interface SyncConflictPrompt {
  localLocator: string
  localPct: number
  remotePct: number
}
const syncConflictPrompt = ref<SyncConflictPrompt | null>(null)

function currentNavSnapshot(): NavSnapshot {
  return {
    cfi: currentCfi.value || lastCfi,
    fraction: currentFraction.value,
    chapterLabel: chapterLabel.value,
    timestamp: Date.now(),
  }
}

async function jumpTo(
  target: string | number | { fraction: number },
  opts: { recordHistory?: boolean } = {},
): Promise<void> {
  if (opts.recordHistory !== false && (currentCfi.value || currentFraction.value > 0)) {
    navHistory.pushBeforeJump(currentNavSnapshot())
  }
  progressSync.markExplicitJump()
  await engine.goTo(target)
  // ★ 这里**不**主动 flush：goTo 会触发 relocate，那一次带着 explicit 标记、不受节流限制。
  //   如果目标位置与当前页相同，relocate 不会发 —— 那说明位置压根没变，没有东西需要同步。
  //   （提前 flush 反而会把"跳转前的旧位置"发上去。）
}

async function navigateHistoryBack(): Promise<void> {
  const prev = navHistory.goBack(currentNavSnapshot())
  if (!prev) return
  await jumpTo(prev.cfi || { fraction: prev.fraction }, { recordHistory: false })
}

async function navigateHistoryForward(): Promise<void> {
  const next = navHistory.goForward(currentNavSnapshot())
  if (!next) return
  await jumpTo(next.cfi || { fraction: next.fraction }, { recordHistory: false })
}

async function jumpToLocalFromConflict(): Promise<void> {
  const prompt = syncConflictPrompt.value
  if (!prompt) return
  syncConflictPrompt.value = null
  await jumpTo(prompt.localLocator)
}

/**
 * 打开书时 foliate 会先发一次 relocate（= 续读位置本身）。
 *
 * ★ 那一次**不同步**：续读位置可能比云端"历史最远"更靠前（用户上次只是翻回去看看），
 *   把它推上去会无谓地触发一次 rewind 语义。真正的阅读位置从下一次翻页开始同步。
 */
let progressSyncReady = false

/**
 * 入队一次进度；引擎/存储异常都不能打断阅读。
 *
 * 用户显式跳转不需要在这里做特殊处理：`jumpTo` 已经打了 explicit 标记，
 * 该标记会让**紧随其后的这次 relocate** 绕过节流，并携带正确的 explicitRewind。
 */
function applyProgressSync(bookId: string, location: RelocateDetail): void {
  if (!progressSyncReady) return
  try {
    progressSync.handleRelocate(bookId, {
      cfi: location.cfi,
      fraction: location.fraction,
      index: location.index,
    })
  } catch (error) {
    console.warn('[reader] 进度入队失败（本地已保存，稍后同步会补上）', error)
  }
}

const bookmarkedItems = computed(() => {
  return annotations.items.value.filter((a) => a.type === 'bookmark')
})

const isBookmarked = computed(() => {
  const cfi = currentCfi.value || lastCfi
  if (!cfi) return false
  return annotations.items.value.some((a) => a.type === 'bookmark' && a.cfi === cfi)
})

async function toggleBookmark(): Promise<void> {
  const cfi = currentCfi.value || lastCfi
  if (!cfi) return
  const existing = annotations.items.value.find((a) => a.type === 'bookmark' && a.cfi === cfi)
  if (existing) {
    await annotations.remove(existing.id)
  } else {
    const snippet = currentExcerpt.value || getCurrentReadableText().replace(/\s+/g, ' ').slice(0, 150)
    await annotations.add({
      type: 'bookmark',
      cfi,
      chapterTitle: chapterLabel.value || t('reader.title'),
      progression: progress.value,
      text: snippet || undefined,
    })
  }
}

async function handleEditNote(ann: AnnotationItem): Promise<void> {
  const current = ann.note ?? ''
  const updated = window.prompt(t('reader.editNote') || '编辑想法/备注', current)
  if (updated !== null && updated !== current) {
    await annotations.update(ann.id, { note: updated.trim() })
  }
}

const tts = useTts()

function getCurrentReadableText(): string {
  if (selectionText.value) return selectionText.value
  if (!currentDoc?.body) return ''
  return (currentDoc.body.innerText || currentDoc.body.textContent || '').trim()
}

let ttsAutoTurnTimer: ReturnType<typeof setTimeout> | null = null

function clearTtsAutoTurn(): void {
  if (ttsAutoTurnTimer !== null) {
    clearTimeout(ttsAutoTurnTimer)
    ttsAutoTurnTimer = null
  }
}

function startTts(): void {
  clearTtsAutoTurn()
  const text = getCurrentReadableText()
  if (!text) return
  emit('tts-started')
  const lang = settings.locale === 'zh-CN' ? 'zh-CN' : 'en-US'
  const chapterAtStart = currentChapterIndex.value
  tts.speak(text, lang, () => {
    if (!ttsOpen.value || !tts.autoTurnPage.value) return
    void turnPage('next').then(() => {
      ttsAutoTurnTimer = setTimeout(() => {
        ttsAutoTurnTimer = null
        if (!ttsOpen.value || !tts.autoTurnPage.value) return
        if (tts.sleepMode.value === 'chapter' && currentChapterIndex.value !== chapterAtStart) {
          tts.setSleepMode('off')
          tts.stop()
          return
        }
        startTts()
      }, 400)
    })
  })
}

function toggleTts(): void {
  if (ttsOpen.value) {
    clearTtsAutoTurn()
    tts.stop()
    ttsOpen.value = false
  } else {
    ttsOpen.value = true
    startTts()
  }
}
const sanitizeSummary = ref('')

/**
 * 顶部状态栏显隐（本次动线优化）。
 *
 * 三种展开方式：
 *   ① 桌面端：光标靠近阅读面顶部自动展开，离开后自动折叠；
 *   ② 移动端：双击正文显示区域切换；
 *   ③ pin（常驻）：不再自动折叠，由工具栏上的 pin 开关控制。
 * 默认**收起**，把整个阅读面完整交给正文。
 */
const barVisible = ref(false)
/** 状态栏常驻开关：从设置读写，由工具栏的 pin 按钮切换并持久化。 */
const barPinned = ref(settings.statusBarPinned)
/**
 * 状态栏的实际渲染条件：pin 时无视 barVisible —— 常驻就是常驻，
 * 光标怎么动都不许把它收掉。
 */
const barShown = computed(() => barPinned.value || barVisible.value)
/** 有浮层打开时栏不许自动收起（否则刚点开目录，栏一收就把入口挡了）。 */
const chromeLocked = computed(
  () =>
    (layout.value.tocMode === 'overlay' && tocOpen.value) || aiPanelOpen.value || glossaryOpen.value,
)
/** 续读提示：只在"确实从上次位置继续"时显示一次。 */
const resumedFrom = ref('')
/**
 * ★ task-4：本次打开用的是**云端权威进度**（另一台设备读到的位置）。
 * locator 在下面 `loadBook` 里解析，这里存服务端信息用于提示与后续 enqueue。
 */
const remoteResume = ref<RemoteProgress | null>(null)
/** 当前书的 contentHash：用来把本地书映射到 server bookId（内容哈希是唯一桥梁）。 */
let contentHash: string | null = null
const contentHashRef = ref<string | null>(null)
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const graphBookId = computed(() => {
  const mapped = lookupServerBookId(contentHashRef.value, resolveEngine())
  if (mapped) return mapped
  return UUID_RE.test(bookId.value) ? bookId.value : ''
})
/** contentHash 是否已经是"可信的完整哈希"（否则不写进进度 op，避免服务端按错副本合并）。 */
let contentHashKnown = false

/** 排版是否处于"拖动中冻结"状态（供 E2E / 调试观测）。 */
const frozen = ref(false)
/**
 * 续读提示是否已被自动收起。
 *
 * ★ 以前这个提示会一直挂在左下角不消失：小屏幕上正好压在正文上，而且它带
 *   `hpf-press cursor-default`，看着像能点、实际点了没反应。现在改成停留一段时间后
 *   自动消失，并加 `pointer-events-none`（它只做一次性告知，不承载交互，不该挡住正文）。
 */
const resumeHintDismissed = ref(false)
/** 续读提示停留时长：够看清，又不会长期占地方。 */
const RESUME_HINT_MS = 4_000

/**
 * ★ 当前章节文档：仅用于挂监听与算坐标（coords.ts 需要它）。
 * 它是 DOM 节点，**绝不**进响应式状态 —— 放闭包普通变量。
 */
let currentDoc: Document | null = null
let unbridge: (() => void) | null = null
let lastSaved = ''
/** 续读提示的自动收起计时器（出现时起、到点停）。 */
let resumeHintTimer: ReturnType<typeof setTimeout> | undefined
/** 状态栏自动收起的计时器（光标离开顶部后起、到点停）。 */
let barHideTimer: ReturnType<typeof setTimeout> | undefined
/**
 * 触屏单击的延迟计时器：等一个短间隔确认没有第二次点击（双击切状态栏）再执行。
 * @see handleTap
 */
let pendingTap: ReturnType<typeof setTimeout> | null = null
/** 阅读面根盒顶边的缓存（状态栏"光标靠近顶部"的判定基准），由 RO 刷新。 */
let viewTop = 0
/** 阅读面根盒的观察器：根盒尺寸变化时刷新顶边缓存。 */
let viewObserver: ResizeObserver | null = null

/** 最近一次 relocate 的 CFI：换屏/旋转后用它把阅读位置拉回来。 */
let lastCfi = ''
/** 已经真正写进章节文档的字号（用于把滑杆的中途值折算成"缩放预览"）。 */
let appliedFontSize = settings.fontSize

/** 划词结果：只把"值"交给 Vue（文本 + 可见矩形数），Range 本身留在闭包里。 */
const selectionText = ref('')
let selectionRange: Range | null = null
/** 选区锚点（主文档视口坐标）：划词操作条要贴着选区出现，而不是永远缩在右下角。 */
const selectionAnchorPoint = ref<{ left: number; top: number } | null>(null)

/**
 * 划词翻译（task-23）。
 *
 * ★ 气泡锚点用**主文档视口坐标**（fixed 定位）：选区在 iframe 里，
 *   必须经 coords.ts 换算（selectionAnchor 已经算好了）。
 *   锚点变化时气泡跟随；选区清空时气泡保持（用户可能想先读完再关）。
 */
const selectionTranslate = useSelectionTranslate()
const bubbleAnchor = ref<{ left: number; top: number } | null>(null)

/** 目标语言跟随界面语言：中文界面→译成中文，英文界面→译成英文。 */
const targetLang = computed(() => (settings.locale === 'zh-CN' ? 'zh-CN' : 'en'))

/**
 * 本书术语表 → 翻译接口的 `glossary` 字段。
 *
 * 这条链路是**服务端已实现**的（POST /v1/ai/translate 的 glossary 进 system 前缀），
 * 所以划词翻译也会遵守已确认的译名 —— 这是术语一致性的实际落点。
 */
const glossary = useGlossary(() => bookId.value, () => targetLang.value)
const glossaryForTranslate = computed(() => glossary.translateGlossary.value)

const themeOrder: ReaderTheme[] = ['light', 'sepia', 'dark', 'ink']
const themeLabel = computed(() => t(`settings.themeName.${settings.readerTheme}`))

/** 墨水屏：翻页提示这类"动效"会在电子墨水屏上留残影，直接关掉。 */
const cueEnabled = computed(() => settings.readerTheme !== 'ink')

/**
 * 把当前选区换算成主文档视口坐标（§5.5 三个坐标空间的换算）。
 * iframe 通过 `doc.defaultView.frameElement` 拿到 —— foliate-js 不暴露它。
 */
function selectionAnchor(): { left: number; top: number } | null {
  if (!currentDoc || !selectionRange) return null
  const frame = currentDoc.defaultView?.frameElement
  if (!(frame instanceof HTMLIFrameElement)) return null
  const anchor = anchorFromRange(selectionRange, frame)
  if (!anchor) return null
  return { left: anchor.rect.left, top: anchor.rect.top }
}

/** M1 的最小划词动作：把选中的文本复制到剪贴板（浮层 UI 在 M2 接入）。 */
async function copySelection(): Promise<void> {
  if (!selectionRange || !selectionText.value) return
  try {
    await navigator.clipboard.writeText(selectionText.value)
  } catch (error) {
    console.warn('[reader] clipboard write failed', error)
  }
  selectionRange = null
  selectionText.value = ''
  selectionAnchorPoint.value = null
  bubbleAnchor.value = null
  selectionTranslate.reset()
}

/**
 * 开始划词翻译：把选中文本交给流式接口。
 *
 * ★ 锚点在这一刻才算（而不是选区一变就算）：这样选区只是"高亮 + 出现操作条"，
 *   不会立刻弹出一个大气泡挡住正文。用户点了「翻译」才需要看译文。
 */
function translateSelection(): void {
  if (selectionText.value === '') return
  const anchor = selectionAnchor()
  if (anchor) bubbleAnchor.value = anchor
  void selectionTranslate.start({
    text: selectionText.value,
    targetLang: targetLang.value,
    bookId: bookId.value,
    glossary: glossaryForTranslate.value,
  })
}

/** 关闭气泡：中止在途请求（★ 取消后不再烧钱）。 */
function closeBubble(): void {
  selectionTranslate.cancel()
  selectionTranslate.reset()
  bubbleAnchor.value = null
}

const FONT_MAP: Record<string, string> = {
  serif: 'Georgia, "Noto Serif CJK SC", "Source Han Serif SC", "Songti SC", serif',
  sans: '-apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif',
  kaiti: '"KaiTi", "STKaiti", "BiauKai", serif',
  system: 'system-ui, -apple-system, sans-serif',
}

function readerStyleInput() {
  // ★ 必须解析成具体值：CSS 变量不跨文档继承，直接写 var(...) 进 iframe 会静默失效。
  const tokens = resolveReaderTokens()
  return {
    fontFamily: FONT_MAP[settings.fontFamily] || tokens.fontFamily,
    fontSize: settings.fontSize,
    lineHeight: settings.lineHeight,
    letterSpacing: 0.01,
    marginBlock: 32,
    paper: tokens.paper,
    ink: tokens.ink,
    textIndent: settings.textIndent,
    einkMode: settings.einkMode,
  }
}

/**
 * ★ 把"阅读面尺寸 + 用户偏好"翻译成 engine 的几何参数（task-12 §3）。
 *
 * 真实的页边距取 `min(用户设置, 当前可用宽度允许的最大值)`：用户偏好优先，
 * 但竖屏窄窗下不能让页边距把正文挤没。
 */
function currentGeometry(): ReflowGeometry {
  const autoCols = layout.value.columns
  const columns: 1 | 2 =
    settings.readingFlow === 'scrolled'
      ? 1
      : settings.columnMode === 'single'
        ? 1
        : settings.columnMode === 'double'
          ? 2
          : autoCols
  return {
    columns,
    maxInlineSize: MAX_INLINE_SIZE,
    marginInline: Math.min(settings.marginInline, maxMarginFor(surfaceSize.value.width)),
    columnGapPercent: COLUMN_GAP_PERCENT,
    flow: settings.readingFlow,
    direction: settings.readingDirection,
  }
}

/** 把几何写进 paginator（会触发一次重排）。**不要**在这里顺带重写样式表。 */
function applyGeometry(geometry: ReflowGeometry): void {
  engine.setLayout(geometry)
}

/** 重排后把阅读位置拉回（旋转 / 换屏 / 侧栏开合都不丢位置）。 */
function restorePosition(): void {
  if (!lastCfi) return
  void engine.goTo(lastCfi).catch(() => {
    // 位置在当前屏已经不存在（例如旋转后落在最后一页之外）：忽略，
    // paginator 自己的 #anchor 机制会把位置夹到最近的有效页。
  })
}

function applyStyles(): void {
  // 记录"已经落定的字号"，下次滑杆变化时用它折算缩放比例。
  appliedFontSize = settings.fontSize
  engine.setStyles(buildReaderStyles(readerStyleInput()))
}

/** 用阅读面当前的实际像素尺寸作为排版初值（首次测量前不能靠窗口宽度猜）。 */
function seedSurfaceSize(): void {
  const el = hostRef.value
  if (!el) return
  const width = el.clientWidth
  const height = el.clientHeight
  if (width > 0 && height > 0) surfaceSize.value = { width, height }
}

/**
 * ★ 图片占位：降低单章大文档初排时的布局反馈循环（profile 证据定位的根因）。
 *
 * 根因：foliate-js 的 Paginator 用 ResizeObserver 观察 **iframe 内的 doc.body**，
 * 图片加载过程中 doc.body 内容高度不断变化 → RO 触发 → `expand()` →
 * `getBoundingClientRect` 强制同步布局 → 单章大书时 expand 被调用上百次，
 * 累计数百毫秒（CPU profile 里 `expand` + `getBoundingClientRect` 占 JS 开销最大头）。
 *
 * 做法：给图片设置 `aspect-ratio`（宽高比占位），让图片在加载前后占据一致的
 * 空间，加载完成不再引起布局跳动，从而减少 RO→expand 的触发次数。
 *   - 已加载的图片直接读 natural 尺寸设宽高比；
 *   - 未加载的用 `decode()` 异步补设（decode 不阻塞主线程）；
 *   - `decoding="async"` 避免图片解码阻塞主线程长任务。
 *
 * 注意：这是**降低布局跳动次数**，不改变图片最终显示尺寸（仍由 foliate-js 的
 * setImageSize 的 max-height/max-width 约束）。
 */
function stabilizeImages(doc: Document): void {
  const imgs = doc.querySelectorAll('img')
  for (const img of imgs) {
    img.setAttribute('decoding', 'async')
    if (img.naturalWidth > 0 && img.naturalHeight > 0) {
      img.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`
      continue
    }
    // 未加载：异步解码后补设宽高比占位。失败（非图片资源等）就忽略。
    void img.decode().then(() => {
      if (img.naturalWidth > 0 && img.naturalHeight > 0) {
        img.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`
      }
    }).catch(() => {})
  }
}

const engine = useFoliateEngine(() => hostRef.value, {
  onReady(book) {
    loading.value = false
    const meta = book.metadata as { title?: unknown; author?: unknown } | undefined
    if (typeof meta?.title === 'string' && meta.title.trim()) {
      bookTitle.value = meta.title.trim()
    }
    if (typeof meta?.author === 'string' && meta.author.trim()) {
      bookAuthor.value = meta.author.trim()
    } else if (Array.isArray(meta?.author) && meta.author.length > 0) {
      const first = meta.author[0] as { name?: string } | string
      bookAuthor.value = typeof first === 'string' ? first : (first?.name ?? '')
    }
    toc.value = (book.toc ?? []).map((item) => ({ label: item.label, target: item.href }))
    seedSurfaceSize()
    applyStyles()
    applyGeometry(currentGeometry())
    void hydrateOfflineDicts()
    setTimeout(() => focusReadingArea(), 50)
  },
  onError(error) {
    loading.value = false
    failed.value = readerErrorMessage(error)
  },
  onRelocate(location: RelocateDetail) {
    progress.value = Math.round(location.fraction * 100)
    currentFraction.value = Math.max(0, Math.min(1, location.fraction))
    chapterLabel.value = location.tocLabel
    currentChapterIndex.value = location.index
    if (graphBookId.value) {
      try {
        window.localStorage.setItem(
          `hpf.graph.progress.v1.${graphBookId.value}`,
          currentFraction.value.toFixed(4),
        )
      } catch {
        // 忽略隐私模式或配额限制
      }
    }
    if (!recapCheckedForBook) {
      recapCheckedForBook = true
      const prevRead = getLastReadTime(bookId.value)
      if (
        graphBookId.value &&
        shouldAutoShowRecap(prevRead, currentFraction.value, DEFAULT_RECAP_IDLE_DAYS)
      ) {
        void recap.trigger()
      }
    }
    recordBookReadTime(bookId.value)
    bookMeta.recordOpened(bookId.value)
    if (location.cfi) {
      lastCfi = location.cfi
      currentCfi.value = location.cfi
    }
    if (location.excerpt) {
      currentExcerpt.value = location.excerpt
    } else {
      const fallback = getCurrentReadableText().replace(/\s+/g, ' ').slice(0, 150)
      if (fallback) currentExcerpt.value = fallback
    }
    persistProgress(location)
    // 首次 relocate 是"续读位置本身"，从第二次开始才是真正的阅读位置。
    progressSyncReady = true
  },
  onLoad(doc) {
    // 每次换页 / 换章节都会来一次：先清掉旧监听，再挂新的。
    unbridge?.()
    currentDoc = doc
    unbridge = bridgeSectionDocument(
      doc,
      {
        onWheel: (delta) => {
          void turn(delta > 0 ? 'next' : 'prev')
        },
        onKey: (event) => handleKey(event),
        onSelection: (selection) => {
          // ★ 只把值交给 Vue；Range 是活对象，留在闭包变量里（§5.2 规则 3）。
          selectionRange = selection?.range ?? null
          selectionText.value = selection?.text ?? ''
          selectionAnchorPoint.value = selection ? selectionAnchor() : null
          // 已载入 StarDict 离线词典且选中短词时，0 延迟本地查词。
          const seq = ++dictLookupSeq
          const picked = (selection?.text ?? '').trim()
          if (picked && picked.length <= 40) {
            void lookupOfflineDict(picked).then((hits) => {
              if (seq === dictLookupSeq) offlineDictHits.value = hits
            })
          } else {
            offlineDictHits.value = []
          }
        },
        onTap: (tap) => handleTap(tap),
        // ★ 触屏双击正文：切换顶部状态栏。桌面端不响应（状态栏由光标靠近触发，
        //   不抢"双击选词"的语义）。
        onDoubleTap: (pointerType) => {
          if (pointerType !== 'mouse') toggleBar()
        },
        // ★ 光标在正文里移动时，由 bridge 把页面纵坐标报回来做"靠近顶部自动展开"
        //   （iframe 内的 pointermove 不会冒泡到主文档，主文档自己收不到）。
        onHover: (pageY) => {
          readingTracker.markActivity()
          onBarHover(pageY)
        },
        onFocus: () => {
          readingTracker.markActivity()
          emit('activate')
        },
      },
      // ★ 热区按阅读面算：分栏排版下 iframe 视口是整章展开宽，不传它热区会整段错位。
      {
        surface: () => hostRef.value,
        shouldInterceptWheel: () => settings.readingFlow !== 'scrolled',
      },
    )
    applyStyles()
    // ★ 图片占位：降低单章大文档初排的布局反馈循环（见 stabilizeImages 注释）。
    stabilizeImages(doc)
  },
  onExternalLink(href) {
    if (href) void platform.system.openExternal(href)
  },
  onFootnote(preview) {
    footnotePreview.value = preview
  },
  onSanitize(stats) {
    sanitizeSummary.value = `剥离 ${stats.removedElements} 元素 / ${stats.removedAttributes} 属性 / ${stats.removedCssUrls} 条 CSS 外链`
  },
})

const { animClasses, turnPage } = usePageTurnAnimation({
  getAnimation: () => settings.pageTurnAnimation,
  isEinkMode: () => settings.einkMode,
  onNext: () => engine.next(),
  onPrev: () => engine.prev(),
})

/**
 * ★ 重排调度器：拖动窗口/侧栏开合/字号滑杆时**不再逐帧重排**。
 * 逐帧重排的实测成本是 7.5ms/步（吃满一整帧 120Hz 预算），
 * 具体机制与取舍见 useReaderReflow.ts 顶部注释。
 */
const reflow = useReaderReflow({
  surface: () => hostRef.value,
  geometry: () => currentGeometry(),
  applyLayout: (geometry) => applyGeometry(geometry),
  applyStyles: () => applyStyles(),
  restore: () => restorePosition(),
  onSize: (width, height) => {
    const previous = surfaceSize.value
    if (previous.width !== width || previous.height !== height) {
      surfaceSize.value = { width, height }
    }
  },
  onFreezeChange: (value) => {
    frozen.value = value
    // 开始冻结时把翻页提示停掉，避免两套 transform 叠在一起。
    if (value) cancelPageTurnCue(hostRef.value)
  },
  enabled: () => !loading.value && engine.ready.value,
  // 电子墨水屏不跟随缩放（拖影比"慢一点"更难接受）。
  allowFreeze: () => settings.readerTheme !== 'ink',
})

/**
 * ★ 进度落盘（task-12 的关键验收项）。
 *
 * 走 progressStore 而不是直接 platform：本地是**同步**写 localStorage，
 * 所以"翻页后立刻读得到"这一点在没有任何后端时也成立；
 * platform（Go 的 progress.json / 将来的服务端）是同一次调用的附带效果。
 */
function persistProgress(location: RelocateDetail): void {
  readingTracker.markActivity()
  if (props.readOnlyProgress) return
  if (!location.cfi || location.cfi === lastSaved) return
  lastSaved = location.cfi
  // 本地优先：localStorage 每次都写（同步、必须成功）。
  rememberProgress(bookId.value, location.cfi, location.fraction, progressBackend.value)
  // 云端：节流后入队（无映射 / 未登录 / 本机书库时自动跳过）。
  applyProgressSync(bookId.value, location)
}

function cycleTheme(): void {
  const index = themeOrder.indexOf(settings.readerTheme)
  settings.setReaderTheme(themeOrder[(index + 1) % themeOrder.length] as ReaderTheme)
}

/**
 * ★ 翻页的唯一入口（工具栏 / 键盘 / 滚轮 / 点击热区共用）。
 *
 * 两件事必须集中做：
 *   1. 排版冻结期间不翻页 —— 那会儿分栏正在变，翻页会落在"错误的一页"上再被拉回；
 *   2. 翻完给一次方向提示（合成层动效），把 scrollLeft 的跳变"盖住"。
 */
async function turn(direction: 'next' | 'prev'): Promise<void> {
  // ★ 键位/滚轮/工具栏这类"明确"的翻页动作，要把触屏单击的延迟动作丢掉：
  //   否则用户已经明确要翻页，那个待定的点击还会在 220ms 后再执行一次。
  clearPendingTap()
  if (reflow.frozen()) return
  if (direction === 'next') await engine.next()
  else await engine.prev()
  if (cueEnabled.value) pageTurnCue(hostRef.value, direction)
}

/** 取消触屏单击的延迟动作（双击切状态栏、或已改为明确翻页时调用）。 */
function clearPendingTap(): void {
  if (pendingTap === null) return
  clearTimeout(pendingTap)
  pendingTap = null
}

/**
 * 键盘翻页：键位由设置决定（可多键、可自定义）。
 *
 * ★ 改造前这里是一组写死的 `case 'ArrowRight': case 'ArrowDown': ...`。
 *   现在先做"归一化 → 命中哪一边"的判定，命中就翻页并吞掉默认行为。
 *
 * ★ 命中后必须 `preventDefault()`：方向键在分页容器里默认会滚动，
 *   不拦就会出现"翻了一页、同时又滚了一点"的错位。
 *
 * ★ 只有命中键位时才 preventDefault —— 用户把某个键改绑到别处后，
 *   那个键的默认行为应当还回去（例如 Ctrl+B 之类自有快捷键在下面先处理）。
 *
 * @returns 是否已消费这次按键
 */
function handlePageTurnKey(event: KeyboardEvent): boolean {
  if (!settings.keyboardPageTurn) return false
  if (matchesKey(event, settings.effectiveNextKeys)) {
    event.preventDefault()
    void turnPage('next')
    return true
  }
  if (matchesKey(event, settings.effectivePrevKeys)) {
    event.preventDefault()
    void turnPage('prev')
    return true
  }
  return false
}

function handleKey(event: KeyboardEvent): void {
  const norm = normalizeKey(event)
  // ★ iframe 内按下全局快捷键不会冒泡到主 window，必须在这里直接转发。
  if (norm === 'Ctrl+K') {
    event.preventDefault()
    event.stopPropagation()
    toggleCommandPalette()
    return
  }
  if (norm === 'Ctrl+\\') {
    event.preventDefault()
    emit('toggle-split')
    return
  }
  if (norm === 'Alt+1') {
    event.preventDefault()
    emit('focus-pane', 'left')
    return
  }
  if (norm === 'Alt+2') {
    event.preventDefault()
    emit('focus-pane', 'right')
    return
  }
  if (norm === 'Ctrl+Shift+X') {
    event.preventDefault()
    emit('swap-split')
    return
  }
  if (event.altKey && !event.ctrlKey && !event.metaKey) {
    if (event.key === 'ArrowLeft') {
      event.preventDefault()
      void navigateHistoryBack()
      return
    }
    if (event.key === 'ArrowRight') {
      event.preventDefault()
      void navigateHistoryForward()
      return
    }
  }
  if (event.key === 'F11') {
    event.preventDefault()
    void toggleFullscreen()
    return
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'b') {
    event.preventDefault()
    if (event.shiftKey) {
      bookmarksOpen.value = !bookmarksOpen.value
    } else {
      void toggleBookmark()
    }
    return
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') {
    event.preventDefault()
    searchOpen.value = !searchOpen.value
    if (searchOpen.value) {
      aiPanelOpen.value = false
      glossaryOpen.value = false
      bilingualOpen.value = false
      typographyOpen.value = false
    }
    return
  }
  // ★ 翻页键放在自有快捷键之后、Escape 之前：Escape 永远优先（关浮层不能被抢），
  //   而 Ctrl+B / Ctrl+F 这类组合键要先于翻页判定 —— 否则用户把翻页绑到
  //   Ctrl+F 时，书签/搜索就再也打不开了。
  if (handlePageTurnKey(event)) return
  switch (event.key) {
    case 'Escape':
      event.preventDefault()
      // ★ 分层关闭：先收掉浮层（气泡 / AI / 术语 / 目录 / 状态栏），再收主功能面板，
      //   收无可收才退出阅读。改造前 Escape 直接返回书库 —— 目录开着时按 Esc 会连书一起关掉。
      if (dismissTopLayer()) break
      if (bookmarksOpen.value) {
        bookmarksOpen.value = false
        break
      }
      if (searchOpen.value) {
        searchOpen.value = false
        break
      }
      if (typographyOpen.value) {
        typographyOpen.value = false
        break
      }
      if (bilingualOpen.value) {
        bilingualOpen.value = false
        break
      }
      if (ttsOpen.value) {
        tts.stop()
        ttsOpen.value = false
        break
      }
      // 如果顶部状态栏隐藏，按 Escape 呼出状态栏
      if (!barShown.value) {
        showBar()
        break
      }
      // 如果全屏，按 Escape 退出全屏
      if (isFullscreen.value) {
        void toggleFullscreen()
        break
      }
      void goBack()
      break
    default:
      break
  }
}

/** 关掉"最上面一层"临时 UI。@returns 是否关掉了东西 */
function dismissTopLayer(): boolean {
  if (bubbleAnchor.value) {
    closeBubble()
    return true
  }
  if (aiPanelOpen.value) {
    aiPanelOpen.value = false
    return true
  }
  if (glossaryOpen.value) {
    glossaryOpen.value = false
    return true
  }
  if (tocOpen.value && layout.value.tocMode === 'overlay') {
    tocOpen.value = false
    return true
  }
  // ★ 状态栏也按"临时浮层"处理：点正文先收掉它，别让它挡着翻页热区。
  if (barVisible.value) {
    barVisible.value = false
    return true
  }
  return false
}

/**
 * ★ 章节正文里的单击（由 bridge 从 iframe 内转发过来）。
 *
 * 动线设计：**先收浮层，再翻页**。
 * 原来点正文既不能翻页也不能关面板 —— 想收起 AI 面板必须精准点到右上角那个 ✕。
 * 现在「点一下正文」= 关掉挡在正文上的东西；没有东西可关时按横向位置翻页。
 */
function handleTap(tap: TapInfo): void {
  // ★ 单击要做的两件事（收浮层 / 按位置翻页）合成**一个动作**。
  //   触屏时整个动作延后执行，这样双击的**第一次**点击不会先把浮层收掉、也不会先翻页 ——
  //   「想双击切状态栏，结果先把状态栏关了 / 先翻了一页」就是这么来的。
  //   鼠标不延后（桌面端没有"双击切状态栏"这条路），保持即时响应。
  const act = (): void => {
    if (dismissTopLayer()) return
    if (!mouseTurnEnabled(tap.pointerType)) return
    // ★ 「鼠标双击才翻页」模式下，单击只收浮层、不翻页。
    //   注意这里用的是 `tap.detail` 而不是自己数时间：`MouseEvent.detail` 由浏览器
    //   维护，双击判定与系统的双击间隔设置天然一致，比自己数 300ms 更准。
    const needsDouble = mouseNeedsDoubleClick(tap.pointerType)
    const isDouble = (tap.detail ?? 1) >= 2
    if (needsDouble && !isDouble) return
    /**
     * ★ 双击翻页模式下，**忽略"有选区"这个否决条件**。
     *
     * 双击在正文里的默认语义是选中一个词，浏览器一定会顺手选中它。
     * 如果沿用"有选区就不翻页"，双击翻页将**永远不生效** —— 这不是理论问题，
     * e2e 实测就是卡在这里（cfi 一直不变）。
     *
     * 只在"用户主动开启双击翻页 + 这次确实是双击"时放行；单击路径不受影响，
     * 所以正常选词（点一下、拖一下）的语义完全不变。
     */
    if (needsDouble && isDouble && tap.hasSelection) {
      // ★ 选区可能在章节文档（iframe）里 —— `window.getSelection()` 看不到它，
      //   要用当前章节文档自己的 selection。两处都清一次，避免留下高亮的词。
      window.getSelection()?.removeAllRanges()
      currentDoc?.getSelection()?.removeAllRanges()
      selectionText.value = ''
      selectionRange = null
    }
    const direction = zoneDirection(tap.ratioX)
    if (direction) void turn(direction)
  }

  if (tap.pointerType === 'touch' || tap.pointerType === 'pen') {
    clearPendingTap()
    pendingTap = setTimeout(() => {
      pendingTap = null
      act()
    }, DOUBLE_TAP_MS)
    return
  }
  act()
}

/**
 * 这一种指针的**单击**要不要翻页。
 *
 * ★ 触屏 / 触控笔永远走单击翻页：移动端没有"双击翻页"的肌肉记忆，也没有 hover，
 *   关掉就等于让手机没法翻页。设置里的"鼠标翻页"只管**鼠标**。
 *
 * ★ 鼠标默认 **off**（用户明确要求）：阅读时手一抖点到边角就跳页，是很烦的误触。
 *   想用鼠标翻页的用户到设置里打开。
 *
 * @param pointerType 触发点击的指针类型
 */
function mouseTurnEnabled(pointerType: TapInfo['pointerType']): boolean {
  if (pointerType !== 'mouse') return true
  return settings.mousePageTurn !== 'off'
}

/**
 * 鼠标是否走"必须双击"模式。
 *
 * 这个模式下单击**不翻页**（只收浮层），双击才翻页 —— 想保留"点一下关浮层"、
 * 又怕误翻页时用。触屏不受影响。
 */
function mouseNeedsDoubleClick(pointerType: TapInfo['pointerType']): boolean {
  if (pointerType !== 'mouse') return false
  return settings.mousePageTurn === 'double'
}

/**
 * ★ 阅读面**内边距**上的点击兜底（翻页热区补漏）。
 *
 * 探针实测：foliate-js 给分栏容器加了左右 `gap/2` 的内边距（paginator.js:322），
 * 于是阅读面最左/最右约 36px 落在 iframe **之外** —— 点那里不会冒泡进章节文档，
 * `bridge` 的 `onTap` 收不到，翻页热区就漏掉了边缘一窄条（而那恰恰是"点边角翻页"
 * 最常点的位置）。
 *
 * 点在 iframe 内时事件**不会**冒泡到宿主，所以这个监听只会收到"点在阅读面盒子上"
 * 的那部分，不会和 bridge 的 onTap 重复触发。
 */
function onSurfaceClick(event: MouseEvent): void {
  if (event.button !== 0) return
  const el = hostRef.value
  if (!el) return
  const box = el.getBoundingClientRect()
  if (box.width <= 0 || box.height <= 0) return
  // Chromium 里 click 都是 PointerEvent，能拿到真实 pointerType。
  // ★ 触屏必须如实上报：handleTap 靠它决定"单击要不要延后"。若这里一律报 mouse，
  //   内边距上的双击第一次点击就会先把状态栏收掉，第二次再切回来 —— 看起来像没反应。
  const pointerType: TapInfo['pointerType'] =
    event instanceof PointerEvent && (event.pointerType === 'touch' || event.pointerType === 'pen')
      ? event.pointerType
      : 'mouse'
  /**
   * ★ 双击的处理顺序（这里踩过坑，写清楚）：
   *   ① 触屏双击 → 切状态栏（与 bridge 的 onDoubleTap 同一语义）；
   *   ② **鼠标**双击 → 只有「双击才翻页」模式才往下走去翻页，
   *      否则维持老语义（切状态栏）。不能无条件 return，否则内边距上双击永远不翻页。
   */
  if (event.detail > 1) {
    if (!mouseNeedsDoubleClick(pointerType)) {
      toggleBar()
      return
    }
  }
  handleTap({
    ratioX: Math.min(1, Math.max(0, (event.clientX - box.left) / box.width)),
    ratioY: Math.min(1, Math.max(0, (event.clientY - box.top) / box.height)),
    pointerType,
    detail: event.detail,
    // 内边距上的点击在 iframe 之外，选区只可能来自主文档。
    hasSelection: !(window.getSelection()?.isCollapsed ?? true),
  })
}

/**
 * 顶部状态栏的动线控制（本次优化）。
 *
 * 为什么监听挂在**阅读器根盒**而不是工具栏上：工具栏默认是收起的，收起来之后
 * 它根本不在可点范围内，"光标靠近顶部"的信号只能由根盒来收。
 *
 * ★ iframe 是 DOM 里的"洞"：指针落在正文上时，宿主的 pointermove 收不到
 *   （事件不冒泡出 iframe）。所以正文内的靠近判定由 bridge 的 onHover 报回来
 *   （见 bridge.ts 的 pointerPageY），这里只处理工具栏 / 侧栏 / 内边距这些宿主区域。
 */

/** 触屏单击翻页前的等待窗口：给"双击切状态栏"留出第二次点击的机会。 */
const DOUBLE_TAP_MS = 220
/** 桌面端光标离阅读面顶边多近（px）时展开状态栏。 */
const NEAR_TOP_PX = 64
/** 光标离开顶部后，再等多久才折叠（ms）：短了容易闪。 */
const HIDE_DELAY_MS = 420

function clearBarHideTimer(): void {
  if (barHideTimer) clearTimeout(barHideTimer)
  barHideTimer = undefined
}

/** 展开状态栏，并取消"即将折叠"的计时（光标在顶部时不许它自己收）。 */
function showBar(): void {
  clearBarHideTimer()
  barVisible.value = true
}

/**
 * 安排一次折叠。
 *
 * ★ 用延迟而不是立刻收：光标从正文挪到工具栏按钮时会短暂跨过留白，
 *   立刻收会让按钮在指尖下消失。pin / 有浮层打开时直接不安排。
 */
function scheduleHideBar(): void {
  if (barPinned.value || chromeLocked.value) return
  clearBarHideTimer()
  barHideTimer = setTimeout(() => {
    barHideTimer = undefined
    if (barPinned.value || chromeLocked.value) return
    barVisible.value = false
  }, HIDE_DELAY_MS)
}

/**
 * 显式切换状态栏（移动端双击正文 / 宿主区域内边距双击）。
 *
 * pin 时直接返回：常驻就是常驻，双击不该把它收掉，否则"常驻"名不副实
 * （要取消常驻请点工具栏上的 pin 按钮）。
 */
function toggleBar(): void {
  clearPendingTap()
  if (barPinned.value) return
  clearBarHideTimer()
  barVisible.value = !barVisible.value
}

/**
 * 指针纵坐标的靠近判定（正文内的坐标由 bridge 转发，宿主的由根盒监听）。
 * @param pageY 页面坐标系下的指针 Y
 */
function onBarHover(pageY: number): void {
  if (barPinned.value) return
  // viewTop 有缓存但不常变：尺寸变化由 RO 刷新，滚动不会改变根盒顶边。
  if (pageY - viewTop <= NEAR_TOP_PX) showBar()
  else scheduleHideBar()
}

/** 根盒上的指针移动（只覆盖工具栏 / 侧栏 / 内边距这些宿主区域）。 */
function onRootPointerMove(event: PointerEvent): void {
  // 触屏没有"悬停"，靠近展开在触屏上没有意义（那条路由双击负责）。
  if (event.pointerType === 'touch') return
  onBarHover(event.clientY)
}

/** 指针离开阅读器：别让状态栏一直亮着。 */
function onRootPointerLeave(): void {
  scheduleHideBar()
}

/** pin 按钮：切换常驻并持久化。 */
function togglePinBar(): void {
  barPinned.value = !barPinned.value
  settings.setStatusBarPinned(barPinned.value)
  clearBarHideTimer()
  if (barPinned.value) barVisible.value = true
}

async function goBack(): Promise<void> {
  await engine.close()
  await router.push('/')
}

async function openTocItem(target: string | number): Promise<void> {
  if (layout.value.tocMode === 'overlay') tocOpen.value = false
  await engine.goTo(target)
}

/** 把字节交给引擎；`lastLocation` 失效时自动降级为从头打开，绝不白屏。 */
async function openBytes(file: File, lastLocation: string): Promise<void> {
  try {
    await engine.open(file, lastLocation ? { lastLocation } : {})
  } catch (error) {
    if (!lastLocation) throw error
    console.warn('[reader] 续读位置失效，改为从头打开', error)
    resumedFrom.value = ''
    await engine.open(file)
  }
}

/** 重新打开一本书之前，把本文件的"每本书"状态复位。 */
const recap = useRecap(
  () => graphBookId.value,
  () => currentFraction.value,
  () => locale.value,
)
let recapCheckedForBook = false

function openAskFromRecap(): void {
  recap.dismiss()
  tocOpen.value = true
  drawerTab.value = 'ask'
}

function resetBookScopedState(): void {
  recapCheckedForBook = false
  recap.dismiss()
  navHistory.reset()
  syncConflictPrompt.value = null
  clearTtsAutoTurn()
  resumedFrom.value = ''
  remoteResume.value = null
  contentHash = null
  contentHashRef.value = null
  contentHashKnown = false
  lastSaved = ''
  progressSyncReady = false
  progressSync.reset()
  bookFormat.value = 'epub'
}

/**
 * 打开书时的进度解析（task-4 验收项的落点）。
 *
 * 优先级：**云端权威（比本地更远 / 本地无记录） > 本地缓存 > platform**。
 * 解析出结果后立刻回填本地缓存 —— 否则下一次打开又会回到旧位置。
 * 传给 foliate 的始终是字面 locator（我们的本地缓存本来就是 foliate 的 CFI 串）。
 */
async function resolveOpenProgress(bookId: string, hash: string | null): Promise<string> {
  if (!syncBookEligible.value) {
    // 本机书库 / 示例书 / 直接打开的本地文件：不做云端解析，行为与 task-12 完全一致。
    return resolveProgress(bookId, progressBackend.value)
  }

  // 已登录时先跑一次完整同步（推 outbox + 拉到 head），保证投影是新鲜的：
  // 否则刚登录 / 刚换设备时 engine.local 还是空的，云端进度会被漏掉。
  // 必须设超时上限（2.5s）：弱网或服务端卡顿时不能阻塞本地开书，超时后直接用本地进度继续。
  if (isLoggedIn()) {
    try {
      const syncEngine = resolveEngine()
      if (syncEngine) {
        await Promise.race([
          syncEngine.run(),
          new Promise<void>((resolve) => setTimeout(resolve, 2500)),
        ])
      }
    } catch (error) {
      // 离线是正常情况：用现有投影 + 本地缓存继续。
      console.warn('[reader] 打开前同步失败，使用本地/现有投影', error)
    }
  }

  const prevLocalLocator = readLocalProgress(bookId)
  const prevLocalPct = Math.round(readLocalFraction(bookId) * 100)

  const resolved = await resolveReaderProgress({
    bookId,
    contentHash: hash,
    engine: resolveEngine(),
    platform: progressBackend.value,
  })

  if (resolved.source === 'remote' && resolved.remote) {
    remoteResume.value = resolved.remote
    const remotePct = Math.round(resolved.remote.progression)
    if (prevLocalLocator && prevLocalPct > 0 && Math.abs(remotePct - prevLocalPct) >= 2) {
      syncConflictPrompt.value = {
        localLocator: prevLocalLocator,
        localPct: prevLocalPct,
        remotePct,
      }
    }
  }
  // 本地缓存 / platform 命中：回填一次（保留原有百分比，platform 命中时按 0 记）。
  if (resolved.locator && resolved.source !== 'remote') {
    cacheResolvedProgress(bookId, resolved.locator)
  }
  return resolved.locator
}

async function loadBook(): Promise<void> {
  loading.value = true
  failed.value = null
  resetBookScopedState()
  try {
    if (isSample.value) {
      // 示例书走 URL：fetch 后转成 File 交给 foliate-js。
      const saved = await resolveOpenProgress(bookId.value, null)
      const res = await fetch('/sample/sample.epub')
      if (!res.ok) throw new Error(`sample.epub: ${res.status}`)
      const blob = await res.blob()
      if (saved) resumedFrom.value = saved
      await openBytes(new File([blob], 'sample.epub', { type: 'application/epub+zip' }), saved)
      return
    }

    let payload = getRememberedBook(bookId.value)
    if (!payload) {
      if (isLocalOnlyBook(bookId.value)) {
        throw new Error(t('reader.empty'))
      }
      payload = await platform.library.openBook(bookId.value)
      rememberBook(payload)
    }
    contentHash = payload.book.contentHash || null
    contentHashRef.value = contentHash
    contentHashKnown = isHexHash(contentHash)
    bookFormat.value = (payload.book.format || 'epub').toLowerCase()

    // ★ 先解析进度，再打开 —— 顺序不能反：foliate 的 init() 只在 open 时接受 lastLocation。
    // 若通过全局笔记中心「跳回原文」携带了 ?cfi=，主栏优先直达该标注位置。
    const queryCfi =
      props.paneId === 'left' && typeof route.query['cfi'] === 'string' ? route.query['cfi'].trim() : ''
    const saved = queryCfi || (await resolveOpenProgress(bookId.value, contentHash))

    // 统一"把字节整理成引擎可吃的 File"（TXT 在此就地转 EPUB，覆盖书库导入/云端下载路径；
    // 其余格式由 prepareBookFile 补上正确 MIME 与扩展名后交给 foliate-js 按魔数分发）。
    const file = prepareBookFile({
      title: payload.book.title || payload.book.id,
      format: payload.book.format || 'epub',
      bytes: new Uint8Array(payload.bytes),
      // 非 TXT 用「id.format」作文件名：id 保证唯一且不含用户文件的特殊字符。
      fallbackName: `${payload.book.id}.${payload.book.format || 'epub'}`,
    })
    if (saved) resumedFrom.value = saved
    await openBytes(file, saved)
    void annotations.refresh()
  } catch (error) {
    loading.value = false
    failed.value = error instanceof Error ? error.message : String(error)
  } finally {
    // 兜底：若 openBytes 因竞态或宿主未就绪提前返回而未触发 onReady，不能永久卡在"正在排版..."。
    if (loading.value && !failed.value) {
      loading.value = false
    }
  }
}

// ★ 横竖屏 / 宽窄屏切换 → 触发引擎重排。
//   页边距不再放在 layout 状态里（它由阅读面实测宽度现算，见 currentGeometry），
//   而阅读面尺寸变化由 reflow 的 ResizeObserver 自己接管，这里只需在"分栏意图"
//   变化时触发一次落定重排。
watch(
  () => [
    layout.value.columns,
    layout.value.orientation,
    layout.value.compact,
    settings.readingFlow,
    settings.columnMode,
    settings.readingDirection,
  ],
  () => reflow.reflowNow(),
)

/**
 * 阅读器右侧面板互斥开关：同一时刻只允许一个面板打开。
 *
 * ★ 为什么必须是函数而不是模板里的一串内联表达式（这是真实 bug 的来源）：
 *   原来写的是
 *     @toggle-typography="typographyOpen = !typographyOpen; ...; typographyOpen = false; ..."
 *   先把 `typographyOpen` 翻转成 true，紧接着同一条语句里又把它设回 false，
 *   于是「Aa」按钮点了**永远打不开**（其它面板同理：AI / 术语 / 双语 / 搜索 / 书签）。
 *   这类"先翻自己、再关别人、结果把自己也关了"的错误在模板字符串里极难看出来，
 *   所以把翻转逻辑抽到 panelToggle.ts（有单测），这里只负责把"别人"列出来。
 */

/** 除「排版设置」外的右侧面板（打开排版时逐个关掉）。 */
function toggleTypography(): void {
  typographyOpen.value = togglePanel(typographyOpen.value, [
    () => (aiPanelOpen.value = false),
    () => (glossaryOpen.value = false),
    () => (bilingualOpen.value = false),
    () => (searchOpen.value = false),
    () => (bookmarksOpen.value = false),
  ])
}

function toggleAiPanel(): void {
  aiPanelOpen.value = togglePanel(aiPanelOpen.value, [
    () => (glossaryOpen.value = false),
    () => (bilingualOpen.value = false),
    () => (typographyOpen.value = false),
    () => (searchOpen.value = false),
    () => (bookmarksOpen.value = false),
  ])
}

function toggleGlossary(): void {
  glossaryOpen.value = togglePanel(glossaryOpen.value, [
    () => (aiPanelOpen.value = false),
    () => (bilingualOpen.value = false),
    () => (typographyOpen.value = false),
    () => (searchOpen.value = false),
    () => (bookmarksOpen.value = false),
  ])
}

function toggleBilingual(): void {
  bilingualOpen.value = togglePanel(bilingualOpen.value, [
    () => (aiPanelOpen.value = false),
    () => (glossaryOpen.value = false),
    () => (typographyOpen.value = false),
    () => (searchOpen.value = false),
    () => (bookmarksOpen.value = false),
  ])
}

function toggleSearch(): void {
  searchOpen.value = togglePanel(searchOpen.value, [
    () => (aiPanelOpen.value = false),
    () => (glossaryOpen.value = false),
    () => (bilingualOpen.value = false),
    () => (typographyOpen.value = false),
    () => (bookmarksOpen.value = false),
  ])
}

const hasStandaloneGraphWindow = computed(
  () => typeof platform.window.openGraphWindow === 'function',
)

/**
 * 人物图谱入口：
 * - 桌面端（具备 openGraphWindow 多窗口能力）默认直接开独立窗口，避免挤进左侧窄抽屉；
 * - 移动端 / Web 端无独立窗口能力时，回退到抽屉内图谱视图。
 */
function openQuoteCard(): void {
  const text = selectionText.value.trim()
  if (!text) return
  quoteCardText.value = text
  quoteCardOpen.value = true
}

function jumpToFootnote(): void {
  const href = footnotePreview.value?.href
  footnotePreview.value = null
  if (href) void jumpTo(href)
}

function toggleGraph(): void {
  if (platform.window.openGraphWindow && graphBookId.value !== '') {
    void platform.window.openGraphWindow(graphBookId.value, currentFraction.value)
    return
  }
  if (tocOpen.value && drawerTab.value === 'graph') {
    tocOpen.value = false
    return
  }
  drawerTab.value = 'graph'
  tocOpen.value = true
}

function toggleBookmarks(): void {
  bookmarksOpen.value = togglePanel(bookmarksOpen.value, [
    () => (aiPanelOpen.value = false),
    () => (glossaryOpen.value = false),
    () => (bilingualOpen.value = false),
    () => (typographyOpen.value = false),
    () => (searchOpen.value = false),
  ])
}

/**
 * 字号滑杆：**逐帧缩放预览**，松手才真正重排。
 *
 * 字号 18→20 时 `scale(20/18)` 的视觉效果和真实改字号一致，
 * 所以拖滑杆的过程可以完全走合成层（零重排），落定时再一次性把新字号写进章节文档。
 * 改造前是 150ms 防抖重排 —— 滑杆拖起来正文"一跳一跳"。
 */
watch(
  () => settings.fontSize,
  (next) => {
    if (loading.value) return
    const factor = appliedFontSize > 0 ? next / appliedFontSize : 1
    reflow.previewScale(factor, true)
  },
)

/**
 * 行高 / 页边距没法用缩放等价表达（行高是"行间距离"，页边距是"留白"，
 * 等比缩放会连字号一起改），所以走短防抖直接重排：90ms 一次，
 * 比改造前的 150ms 明显跟手，又不会每帧重排。
 */
const reflowForTypography = useDebounceFn(() => {
  if (loading.value) return
  reflow.reflowNow(true)
}, 90)

watch(() => [settings.lineHeight, settings.marginInline], reflowForTypography)

// 字体 / 缩进 / 墨水屏：无法用缩放等价，样式与几何都要重算。
watch(
  () => [settings.fontFamily, settings.textIndent, settings.einkMode],
  () => {
    applyStyles()
    reflow.reflowNow()
  },
)
// ★ 换主题（含"夜间模式"按钮）必须重写 iframe 里的样式表：
//   主文档的 data-reader-theme 变化不会自动传播到章节文档。
// flush: 'post' —— data-reader-theme 属性由 stores/settings.ts 的 watcher 写，
// 必须等那一步生效后再 `getComputedStyle` 读变量，否则会读到旧主题的颜色。
watch(
  () => settings.readerTheme,
  () => {
    applyStyles()
  },
  { flush: 'post' },
)
/**
 * 目录只做**单向**收敛：从常驻侧栏切到浮层时把它收起来，免得浮层盖住正文。
 *
 * ★ 反向（overlay → sidebar）**故意不自动展开**。改造前这里会自动 `tocOpen = true`，
 *   于是每次把窗口拖宽、旋转屏幕，目录都会"自己弹出来" —— 用户抱怨的正是这个
 *   「一调整窗口就又弹出来」。目录的开合现在只由用户点击决定。
 */
watch(() => layout.value.tocMode, (mode, previous) => {
  if (mode === 'overlay' && previous === 'sidebar') tocOpen.value = false
})

/**
 * 续读提示：出现后停留 RESUME_HINT_MS 自动消失（改造前会一直挂着）。
 *
 * ★ 之所以给到 4s：这条提示是"我从上次位置继续了"的唯一反馈，太短根本没人看见；
 *   但它只承担告知，不能长期占住正文（小屏幕上尤其挡字）。
 */
watch([resumedFrom, loading], ([value, isLoading]) => {
  if (resumeHintTimer) clearTimeout(resumeHintTimer)
  resumeHintTimer = undefined
  if (!value) return
  resumeHintDismissed.value = false
  // ★ 加载没结束之前不开始计时：否则冷启动慢一点，提示还没被人看见就已经到期了
  //   （E2E 里"重开必须看到续读提示"那句断言会因此变成假阴性）。
  if (isLoading) return
  resumeHintTimer = setTimeout(() => {
    resumeHintTimer = undefined
    resumeHintDismissed.value = true
  }, RESUME_HINT_MS)
})

function onWindowMouseMove(event: MouseEvent): void {
  // 顶栏收起时，鼠标移至顶部边缘自动呼出
  if (!barShown.value && event.clientY <= 8) {
    showBar()
  }
}

function onWindowKey(event: KeyboardEvent): void {
  if (!props.isActive) return
  const target = event.target
  if (!(target instanceof HTMLElement)) return
  // 焦点在章节文档里：bridge 已经在章节文档内处理过一次，这里让开，
  // 否则同一次按键会被处理两遍（第一下关浮层、第二下直接退出阅读器）。
  if (target instanceof HTMLIFrameElement) return
  // 输入框里的按键不抢（否则搜索框里没法敲方向键 / 空格）。
  if (isEditable(target)) return

  // ★ Esc 是全局的：焦点在工具栏按钮上也要能分层关闭。
  //   改造前只认 body/html，点完按钮再按 Esc 就"没反应"（踩过的坑）。
  if (event.key === 'Escape') {
    handleKey(event)
    return
  }
  // 翻页键只在焦点不在控件上时接管，否则会抢走工具栏按钮的空格 / 方向键，
  // 键盘用户就没法操作工具栏了。
  if (target === document.body || target === document.documentElement) handleKey(event)
}

/** 是否为可输入元素（这些元素里的按键不该被全局快捷键抢走）。 */
function isEditable(el: HTMLElement): boolean {
  const tag = el.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable
}

onMounted(async () => {
  // 先把观察器挂上：首次观测会回填阅读面尺寸，排版几何才能按真实可用宽度算。
  reflow.attach()
  // ★ 状态栏的"靠近顶部"判定要用根盒顶边：缓存起来，由 RO 刷新。
  //   不能每次 pointermove 都 getBoundingClientRect —— 那等于在指针事件里强制布局，
  //   而指针事件每秒能来上百次。
  const root = rootRef.value
  if (root) {
    viewTop = root.getBoundingClientRect().top
    viewObserver = new ResizeObserver(() => {
      viewTop = root.getBoundingClientRect().top
    })
    viewObserver.observe(root)
  }
  void loadBook()
  // 主文档也要挂键盘监听：iframe 被替换的瞬间焦点会丢。
  window.addEventListener('keydown', onWindowKey)
  window.addEventListener('mousemove', onWindowMouseMove)

  if (platform.window?.isFullscreen) {
    try {
      isFullscreen.value = await platform.window.isFullscreen()
    } catch {
      // 容错
    }
  }
  if (platform.window?.onFullscreenChanged) {
    cleanupFullscreenWatcher = platform.window.onFullscreenChanged((val) => {
      isFullscreen.value = val
    })
  }

  // 给宿主容器挂载滚轮翻页监听：在文字外围、两侧留白区域滚动鼠标也能翻页（滚动模式下放行自然滚动）
  if (hostRef.value) {
    const hostWheel = createWheelTurnHandler(
      (delta) => {
        if (delta > 0) void turnPage('next')
        else void turnPage('prev')
      },
      { shouldInterceptWheel: () => settings.readingFlow !== 'scrolled' },
    )
    const el = hostRef.value
    el.addEventListener('wheel', hostWheel, { passive: false })
    unbindHostWheel = () => el.removeEventListener('wheel', hostWheel)
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKey)
  window.removeEventListener('mousemove', onWindowMouseMove)
  cleanupFullscreenWatcher?.()
  unbindHostWheel?.()
  tts.stop()
  unbridge?.()
  unbridge = null
  currentDoc = null
  // ★ 离开阅读页前把"最后一页"的进度入队：节流窗口内未发的部分不能丢。
  try {
    if (!props.readOnlyProgress && progressSyncReady) progressSync.flush()
  } catch (error) {
    console.warn('[reader] 退出时进度入队失败（本地已保存）', error)
  }
  reflow.dispose()
  viewObserver?.disconnect()
  viewObserver = null
  clearBarHideTimer()
  clearPendingTap()
  if (resumeHintTimer) clearTimeout(resumeHintTimer)
  resumeHintTimer = undefined
  void engine.close()
})

/**
 * 划词操作条的位置：贴着选区出现（而不是永远缩在右下角）。
 *
 * 锚点拿不到时（程序化选区的极端情况）退回右下角 —— 宁可位置不够聪明，
 * 也不能"选区有了但操作条不见了"。
 */
const selectionBarStyle = computed<Record<string, string>>(() => {
  const anchor = selectionAnchorPoint.value
  if (!anchor) return { left: 'auto', right: '12px', bottom: '12px', top: 'auto' }
  // 操作条估计宽度：只用来做水平钳制，宁窄勿溢出。
  const estimated = 260
  const margin = 12
  const viewportWidth = window.innerWidth
  const left = Math.max(margin, Math.min(anchor.left, viewportWidth - estimated - margin))
  // 选区上方放得下就放上方（不挡正在读的那一行），放不下就放下方。
  const above = anchor.top > 64
  return {
    left: `${left}px`,
    top: `${above ? Math.round(anchor.top - 46) : Math.round(anchor.top + 26)}px`,
    right: 'auto',
    bottom: 'auto',
  }
})

defineExpose({
  focusReadingArea,
  getToc: () => toc.value,
  getBookTitle: () => bookTitle.value || chapterLabel.value || t('reader.title'),
  jumpTo,
  toggleSearch,
  toggleToc: () => { tocOpen.value = !tocOpen.value },
  toggleGraph,
  openAsk: () => {
    drawerTab.value = 'ask'
    tocOpen.value = true
  },
  triggerRecap: () => { void recap.trigger({ force: true }) },
  cycleTheme,
  stopTts: () => {
    tts.stop()
    ttsOpen.value = false
  },
})
</script>

<template>
  <div
    ref="rootRef"
    data-testid="reader-view"
    class="relative flex h-full w-full overflow-hidden bg-[var(--reader-paper)]"
    :data-orientation="layout.orientation"
    :data-frozen="frozen ? 'true' : 'false'"
    :data-bar="barShown ? 'visible' : 'hidden'"
    :data-bar-pinned="barPinned ? 'true' : 'false'"
    :data-pane-id="props.paneId"
    :data-pane-active="props.isActive ? 'true' : 'false'"
    @pointerdown.capture="emit('activate')"
    @pointermove="onRootPointerMove"
    @pointerleave="onRootPointerLeave"
  >
    <!-- 分屏激活指示条（顶部 2px 极细高亮，明确当前键盘焦点归属） -->
    <div
      v-if="props.isSplit"
      aria-hidden="true"
      class="pointer-events-none absolute inset-x-0 top-0 z-30 h-0.5 transition-opacity duration-150"
      :class="props.isActive ? 'bg-[var(--color-accent)] opacity-100' : 'bg-transparent opacity-0'"
    />
    <!--
      顶部状态栏/工具栏：**默认收起**（见 barShown）。
      ★ 进出都用 .t-bar 过渡，只动 opacity / translateY —— 纯合成，
        不会因为"展开一个 48px 的条"而触发布局。
      ★ 只有常驻（barPinned）时才给下方让出 pt-12（48px）；自动隐藏模式下
        工具栏作为悬浮层（absolute top-0 z-10）覆盖在顶部之上，绝不改变阅读面高度，
        避免悬停展开/收起时触发 ResizeObserver 导致缩放与不稳定翻页。
    -->
    <Transition name="t-bar">
      <ReaderToolbar
        v-if="barShown"
        :chapter="chapterLabel"
        :progress="progress"
        :toc-open="tocOpen"
        :sanitize-summary="sanitizeSummary"
        :compact="layout.compact"
        :orientation="layout.orientation"
        :columns="layout.columns"
        :theme-label="themeLabel"
        :title="t('reader.title')"
        :bookmarked="isBookmarked"
        :bookmarks-open="bookmarksOpen"
        :bookmark-count="bookmarkedItems.length"
        :search-open="searchOpen"
        :typography-open="typographyOpen"
        :bilingual-open="bilingualOpen"
        :tts-open="ttsOpen"
        :ai-open="aiPanelOpen"
        :glossary-open="glossaryOpen"
        :graph-open="tocOpen && drawerTab === 'graph'"
        :is-fullscreen="isFullscreen"
        :pinned="barPinned"
        :show-window-controls="props.showWindowControls"
        :can-split="props.canSplit"
        :is-split="props.isSplit"
        :pane-id="props.paneId"
        :read-only-progress="props.readOnlyProgress"
        @back="goBack"
        @prev="turnPage('prev')"
        @next="turnPage('next')"
        @toggle-toc="tocOpen = !tocOpen"
        @cycle-theme="cycleTheme"
        @toggle-ai="toggleAiPanel"
        @toggle-glossary="toggleGlossary"
        @toggle-graph="toggleGraph"
        @toggle-bilingual="toggleBilingual"
        @toggle-tts="toggleTts"
        @toggle-typography="toggleTypography"
        @toggle-search="toggleSearch"
        @toggle-bookmark="toggleBookmark"
        @toggle-bookmarks="toggleBookmarks"
        @toggle-fullscreen="toggleFullscreen"
        @toggle-pin="togglePinBar"
        @toggle-split="emit('toggle-split')"
        @swap-split="emit('swap-split')"
        @close-split="emit('close-split')"
        @open-palette="openCommandPalette()"
      />
    </Transition>

    <!--
      ★ 仅在 barPinned（常驻模式）时让出 48px（pt-12）；自动隐藏模式下保持 pt-0，
      由工具栏自身作为顶部悬浮层盖在阅读面上方，避免悬停显隐引起阅读面尺寸变化与重排翻页。
    -->
    <div class="flex min-h-0 w-full flex-1" :class="barPinned ? 'pt-12' : 'pt-0'">
      <!--
        宽屏横屏：目录常驻侧栏（不覆盖正文），可折叠。
        ★ 刻意**不给侧栏做宽度过渡**：侧栏是布局参与者，宽度一动正文宽度就跟着动，
        每帧都会触发重排 —— 那正好是我们要消灭的"阻滞感"。
        这里改成"盒子瞬时到位 + 内容淡入"（.hpf-rise-in）。
      -->
      <aside
        v-if="layout.tocMode === 'sidebar' && tocOpen"
        data-testid="toc-sidebar"
        class="hpf-rise-in w-72 shrink-0 overflow-auto border-r border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-3 flex flex-col"
        :class="!barPinned && barShown ? 'mt-12' : 'mt-0'"
      >
        <ReaderDrawer
          v-model:tab="drawerTab"
          :toc="toc"
          :annotations="annotations.items.value"
          :engine="engine"
          :book-title="chapterLabel || t('reader.title')"
          :compact="layout.compact"
          :show-close="false"
          :book-id="graphBookId"
          :book-format="bookFormat"
          :current-progress="currentFraction"
          :hide-graph-tab="hasStandaloneGraphWindow"
          @jump-toc="openTocItem"
          @jump-annotation="(ann) => { void jumpTo(ann.cfi) }"
          @jump-cfi="(cfi) => { void jumpTo(cfi) }"
          @jump-progress="(f) => { void jumpTo({ fraction: f }) }"
          @open-recap="() => { void recap.trigger({ force: true }) }"
          @delete-annotation="(ann) => annotations.remove(ann.id)"
          @edit-note="handleEditNote"
        />
      </aside>

      <!--
        阅读区：必须是有确定尺寸的容器，否则 paginator 算出 0 页 = 白屏。
        ★ hpf-reader-surface 提供 overflow:hidden + contain:paint：
          拖动期间内容按旧尺寸渲染再由 transform 缩放贴合新尺寸，需要裁剪。
      -->
      <div
        ref="hostRef"
        data-testid="reader-host"
        tabindex="-1"
        class="hpf-reader-surface relative min-h-0 min-w-0 flex-1 overflow-hidden outline-none [perspective:1200px]"
        :class="animClasses"
        @click="onSurfaceClick"
      />
    </div>

    <!-- 窄屏 / 竖屏：目录遮罩层 + 抽屉动画 -->
    <Transition name="t-fade">
      <div
        v-if="tocOpen && layout.tocMode === 'overlay'"
        class="absolute inset-x-0 bottom-0 z-[15] bg-black/25"
        :class="barShown ? 'top-12' : 'top-0'"
        data-testid="toc-scrim"
        @click="tocOpen = false"
      />
    </Transition>
    <!--
      ★ 抽屉从状态栏下沿开始（栏在 → top-12，栏收起 → top-0），不要 `inset-y-0`：
        盖住工具栏会让"再点一次 ☰ 关掉目录"变成点不到（点到的其实是抽屉本身）。
        目录打开期间 chromeLocked 会拦住自动收起，所以正常情况下栏一定还在；
        但 pin 关闭 + 显式折叠这类路径也可能让栏不在，两种情形都要对得上。
    -->
    <Transition name="t-slide-left">
      <aside
        v-if="tocOpen && layout.tocMode === 'overlay'"
        data-testid="toc-overlay"
        class="absolute bottom-0 left-0 z-20 w-[80vw] max-w-xs overflow-auto border-r border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-4 shadow-xl flex flex-col"
        :class="barShown ? 'top-12' : 'top-0'"
      >
        <ReaderDrawer
          v-model:tab="drawerTab"
          :toc="toc"
          :annotations="annotations.items.value"
          :engine="engine"
          :book-title="chapterLabel || t('reader.title')"
          :compact="layout.compact"
          :show-close="true"
          :book-id="graphBookId"
          :book-format="bookFormat"
          :current-progress="currentFraction"
          :hide-graph-tab="hasStandaloneGraphWindow"
          @close="tocOpen = false"
          @jump-toc="(target) => { openTocItem(target); tocOpen = false }"
          @jump-annotation="(ann) => { void jumpTo(ann.cfi); tocOpen = false }"
          @jump-cfi="(cfi) => { void jumpTo(cfi); tocOpen = false }"
          @jump-progress="(f) => { void jumpTo({ fraction: f }); tocOpen = false }"
          @open-recap="() => { tocOpen = false; void recap.trigger({ force: true }) }"
          @delete-annotation="(ann) => annotations.remove(ann.id)"
          @edit-note="handleEditNote"
        />
      </aside>
    </Transition>

    <!-- 窄屏 / 触屏底部操作栏（Bottom Dock）：单手拇指热区直达高频功能 -->
    <Transition name="t-bar">
      <ReaderBottomBar
        v-if="layout.compact && barShown && !tocOpen"
        :progress="progress"
        :chapter="chapterLabel || t('reader.title')"
        :toc-open="tocOpen"
        :graph-open="tocOpen && drawerTab === 'graph'"
        :ai-open="aiPanelOpen"
        :tts-open="ttsOpen"
        :typography-open="typographyOpen"
        :theme-label="themeLabel"
        @prev="turnPage('prev')"
        @next="turnPage('next')"
        @toggle-toc="tocOpen = !tocOpen"
        @toggle-graph="toggleGraph"
        @toggle-ai="toggleAiPanel"
        @toggle-tts="toggleTts"
        @cycle-theme="cycleTheme"
        @toggle-typography="toggleTypography"
      />
    </Transition>

    <!-- 沉浸全屏阅读时的微型底角进度提示（极淡透明度，避免干扰阅读） -->
    <div
      v-if="!barShown && !loading"
      class="pointer-events-none absolute bottom-2 right-4 z-10 select-none text-[11px] tabular-nums tracking-wider text-[var(--color-text-secondary)] opacity-35"
    >
      {{ chapterLabel ? `${chapterLabel} · ` : '' }}{{ progress }}%
    </div>

    <Transition name="t-fade">
      <p
        v-if="loading"
        data-testid="reader-loading"
        class="pointer-events-none absolute inset-0 z-30 flex items-center justify-center bg-[var(--reader-paper)] text-sm text-[var(--color-text-secondary)]"
      >
        {{ t('reader.loading') }}
      </p>
    </Transition>

    <Transition name="t-fade">
      <p
        v-if="failed"
        data-testid="reader-error"
        class="absolute left-1/2 top-20 z-30 -translate-x-1/2 rounded-lg border border-danger/30 bg-danger/10 px-4 py-3 text-sm text-danger-fg"
      >
        {{ t('reader.failed') }}：{{ failed }}
      </p>
    </Transition>

    <!--
      续读提示：只做一次性告知。
      ★ pointer-events-none：它压在正文左下角，会吃掉那里的翻页点击 ——
        改造前带 hpf-press / cursor-default，看着能点、点了没反应，还挡住热区。
      ★ 到点自动消失（RESUME_HINT_MS），不再常驻；Transition 保留淡出。
      ★ task-4：位置来自云端权威进度时明确告知（多设备用户的关键反馈）。
    -->
    <Transition name="t-rise">
      <p
        v-if="resumedFrom && !loading && !resumeHintDismissed"
        data-testid="reader-resumed"
        class="pointer-events-none absolute bottom-3 left-3 z-20 rounded-full bg-[var(--color-surface-raised)]/90 px-3 py-1 text-xs text-[var(--color-text-secondary)] shadow"
      >
        <Cloud
          v-if="remoteResume"
          data-testid="reader-resumed-cloud"
          class="mr-1 h-3 w-3"
          aria-hidden="true"
        />
        {{ t('reader.resumed', { n: progress }) }}
      </p>
    </Transition>

    <!-- 阅读位置历史回跳药丸（Alt+← / Alt+→） -->
    <Transition name="t-fade">
      <div
        v-if="(navHistory.canGoBack.value || navHistory.canGoForward.value) && !loading"
        data-testid="nav-history-bar"
        class="absolute bottom-3 left-3 z-20 flex items-center gap-1 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/90 px-2 py-1 text-[11px] text-[var(--color-text-secondary)] shadow backdrop-blur-sm"
      >
        <button
          v-if="navHistory.canGoBack.value"
          type="button"
          data-testid="nav-history-back"
          class="flex items-center gap-1 rounded-full px-1.5 py-0.5 transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
          :title="t('reader.historyBackHint')"
          @click="void navigateHistoryBack()"
        >
          <ArrowLeft aria-hidden="true" class="h-3 w-3" />
          <span class="max-w-[10rem] truncate tabular-nums">
            {{
              navHistory.lastBack.value
                ? `${t('reader.historyBack')} · ${Math.round(navHistory.lastBack.value.fraction * 100)}%`
                : t('reader.historyBack')
            }}
          </span>
        </button>
        <button
          v-if="navHistory.canGoForward.value"
          type="button"
          data-testid="nav-history-forward"
          class="flex items-center rounded-full p-1 transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
          :title="t('reader.historyForwardHint')"
          @click="void navigateHistoryForward()"
        >
          <ArrowRight aria-hidden="true" class="h-3 w-3" />
        </button>
      </div>
    </Transition>

    <!-- 跨设备进度冲突提示（允许一键回到本机旧位置） -->
    <Transition name="t-rise">
      <div
        v-if="syncConflictPrompt && !loading"
        data-testid="sync-conflict-prompt"
        class="absolute top-14 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2.5 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-3.5 py-1.5 text-xs text-[var(--color-text-primary)] shadow-lg backdrop-blur-md"
      >
        <Cloud aria-hidden="true" class="h-3.5 w-3.5 shrink-0 text-[var(--color-accent)]" />
        <span class="whitespace-nowrap">
          {{ t('reader.syncConflictHint', { remote: syncConflictPrompt.remotePct, local: syncConflictPrompt.localPct }) }}
        </span>
        <button
          type="button"
          data-testid="sync-conflict-local"
          class="rounded-full bg-[var(--color-surface-sunken)] px-2.5 py-0.5 font-medium text-[var(--color-accent)] transition hover:bg-[var(--color-accent)] hover:text-[var(--color-accent-contrast)]"
          @click="void jumpToLocalFromConflict()"
        >
          {{ t('reader.syncConflictReturnLocal', { n: syncConflictPrompt.localPct }) }}
        </button>
        <button
          type="button"
          data-testid="sync-conflict-dismiss"
          class="text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]"
          @click="syncConflictPrompt = null"
        >
          {{ t('reader.syncConflictKeep') }}
        </button>
      </div>
    </Transition>

    <!-- 前情提要浮卡（Previously On...） -->
    <RecapCard
      :visible="recap.visible.value"
      :status="recap.status.value"
      :text="recap.text.value"
      :characters="recap.characters.value"
      :chapter-count="recap.chapterCount.value"
      :error-text="recap.errorText.value"
      :quota-message="recap.quotaMessage.value"
      :from-cache="recap.fromCache.value"
      :progress-pct="progress"
      @dismiss="recap.dismiss()"
      @refresh="() => { void recap.trigger({ force: true }) }"
      @open-ask="openAskFromRecap"
    />

    <!-- 排版与翻页动画设置 Popover (Aa) -->
    <div
      v-if="typographyOpen"
      class="fixed inset-0 z-20"
      @click="typographyOpen = false"
    />
    <ReaderSettingsPopover
      :open="typographyOpen"
      @close="typographyOpen = false"
    />

    <!-- 双语对照面板 (⇄ 译) -->
    <BilingualView
      v-if="bilingualOpen"
      :book-id="bookId"
      :format="bookFormat"
      :current-chapter-index="currentChapterIndex"
      @jump-to-chapter="(idx) => jumpTo(idx)"
      @close="bilingualOpen = false"
    />

    <!-- TTS 朗读播放条 (🔊) -->
    <TtsPlayer
      v-if="ttsOpen"
      :status="tts.status.value"
      :rate="tts.rate.value"
      :text="tts.currentText.value || getCurrentReadableText()"
      :voice-name="tts.voiceName.value"
      :voices="tts.availableVoices.value"
      :auto-turn-page="tts.autoTurnPage.value"
      :sleep-mode="tts.sleepMode.value"
      :sleep-remaining-sec="tts.sleepRemainingSec.value"
      @play="startTts"
      @pause="tts.pause()"
      @resume="tts.resume()"
      @stop="clearTtsAutoTurn(); tts.stop()"
      @update:rate="(r) => (tts.rate.value = r)"
      @update:voice-name="(name) => tts.setVoiceName(name)"
      @update:auto-turn-page="(v) => (tts.autoTurnPage.value = v)"
      @update:sleep-mode="(m) => tts.setSleepMode(m)"
      @close="clearTtsAutoTurn(); tts.clearSleepTimer(); tts.stop(); ttsOpen = false"
    />

    <!-- 搜索面板 (🔍) -->
    <div
      v-if="searchOpen"
      class="fixed inset-0 z-20"
      @click="searchOpen = false"
    />
    <div
      v-if="searchOpen"
      class="absolute left-2 sm:left-4 top-14 z-30 flex max-h-[calc(100vh-4.5rem)] w-[min(92vw,24rem)] flex-col rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] shadow-2xl overflow-hidden"
    >
      <ReaderSearchPanel
        :open="searchOpen"
        :engine="engine"
        :compact="layout.compact"
        @jump="(cfi) => jumpTo(cfi)"
        @close="searchOpen = false"
      />
    </div>

    <!-- 书签查看与管理 Popover (★ / 🔖) -->
    <div
      v-if="bookmarksOpen"
      class="fixed inset-0 z-20"
      @click="bookmarksOpen = false"
    />
    <ReaderBookmarksPopover
      :open="bookmarksOpen"
      :bookmarks="bookmarkedItems"
      :current-cfi="currentCfi"
      :current-chapter="chapterLabel"
      :is-current-bookmarked="isBookmarked"
      @close="bookmarksOpen = false"
      @jump="(b) => { void jumpTo(b.cfi); bookmarksOpen = false }"
      @delete="(b) => void annotations.remove(b.id)"
      @toggle-current="toggleBookmark"
      @update-note="(b, note) => void annotations.update(b.id, { note })"
    />

    <!-- 整书翻译面板 -->
    <Transition name="t-pop">
      <BookTranslatePanel
        v-if="aiPanelOpen"
        :book-id="bookId"
        :book-title="chapterLabel || t('reader.title')"
        :format="bookFormat"
        @close="aiPanelOpen = false"
      />
    </Transition>

    <!-- 术语表面板 -->
    <Transition name="t-pop">
      <GlossaryPanel
        v-if="glossaryOpen"
        :book-id="bookId"
        :target-lang="targetLang"
        @close="glossaryOpen = false"
      />
    </Transition>

    <!--
      划词操作条：贴着选区出现（竖屏也不挡正文）。
      ★ 气泡打开后收起操作条：两套浮层挤在同一处既挡字也抢点击。
    -->
    <Transition name="t-rise">
      <div
        v-if="selectionText && !bubbleAnchor"
        data-testid="selection-bar"
        class="fixed z-20 flex max-w-[min(92vw,24rem)] flex-col gap-1.5 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-3 py-2 text-xs shadow-lg"
        :style="selectionBarStyle"
      >
        <div
          v-if="offlineDictHits.length > 0"
          data-testid="offline-dict-card"
          class="max-h-32 overflow-auto border-b border-[var(--color-border-subtle)] pb-1.5 text-[11px] leading-relaxed"
        >
          <div v-for="(hit, idx) in offlineDictHits" :key="idx" class="mb-1 last:mb-0">
            <span class="font-semibold text-[var(--color-text-primary)]">{{ hit.word }}</span>
            <span class="ml-1.5 text-[10px] text-[var(--color-text-tertiary)]">{{ hit.dictName }}</span>
            <p class="mt-0.5 whitespace-pre-line text-[var(--color-text-secondary)]">{{ hit.definition }}</p>
          </div>
        </div>
        <div class="flex items-center gap-2">
          <span class="max-w-[24ch] truncate">{{ t('reader.selected', { n: selectionText.length }) }}</span>
          <button
            type="button"
            data-testid="selection-translate"
            class="hpf-press hpf-focus rounded bg-[var(--color-accent)] px-2 py-1 text-xs font-medium text-[var(--color-accent-contrast)]"
            @click="translateSelection"
          >
            {{ t('ai.translate') }}
          </button>
          <button
            type="button"
            data-testid="selection-quote-card"
            class="hpf-press hpf-focus rounded px-2 py-1 text-xs hover:bg-[var(--color-surface-sunken)]"
            @click="openQuoteCard"
          >
            {{ t('reader.quoteCard') }}
          </button>
          <button type="button" class="hpf-press hpf-focus rounded px-2 py-1 text-xs" @click="copySelection">
            {{ t('reader.copy') }}
          </button>
        </div>
      </div>
    </Transition>

    <!-- 脚注 / 尾注原位预览浮卡 -->
    <Transition name="t-pop">
      <div
        v-if="footnotePreview"
        data-testid="footnote-popover"
        class="fixed bottom-14 left-1/2 z-40 w-[min(92vw,30rem)] -translate-x-1/2 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-4 shadow-2xl"
      >
        <div class="mb-2 flex items-center justify-between gap-2 border-b border-[var(--color-border-subtle)] pb-2">
          <span class="text-xs font-semibold text-[var(--color-text-primary)]">
            {{ t('reader.footnoteTitle') }} · {{ footnotePreview.label }}
          </span>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="rounded px-2 py-0.5 text-[11px] font-medium text-[var(--color-accent)] hover:bg-[var(--color-surface-sunken)]"
              @click="jumpToFootnote"
            >
              {{ t('reader.footnoteJump') }}
            </button>
            <button
              type="button"
              class="rounded px-1.5 py-0.5 text-xs text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
              @click="footnotePreview = null"
            >
              ×
            </button>
          </div>
        </div>
        <p class="max-h-48 overflow-auto text-xs leading-relaxed text-[var(--color-text-primary)]">
          {{ footnotePreview.text }}
        </p>
      </div>
    </Transition>

    <!-- 金句卡片生成弹窗 -->
    <QuoteCardModal
      :open="quoteCardOpen"
      :text="quoteCardText"
      :book-title="bookTitle || chapterLabel || t('reader.title')"
      :book-author="bookAuthor"
      @close="quoteCardOpen = false"
    />

    <!-- 划词翻译气泡（task-23）：跟随选区，流式显示译文 -->
    <Transition name="t-pop">
      <TranslateBubble
        v-if="bubbleAnchor"
        :anchor="bubbleAnchor"
        :source="selectionText"
        :status="selectionTranslate.status.value"
        :text="selectionTranslate.text.value"
        :error-text="selectionTranslate.errorText.value"
        :quota-message="selectionTranslate.quotaMessage.value"
        @translate="translateSelection"
        @cancel="selectionTranslate.cancel()"
        @retry="translateSelection"
        @close="closeBubble"
      />
    </Transition>
  </div>
</template>
