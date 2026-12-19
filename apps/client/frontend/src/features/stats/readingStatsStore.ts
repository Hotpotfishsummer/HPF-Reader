import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

export interface ReadingStatsData {
  /** YYYY-MM-DD -> 有效阅读秒数 */
  dailySeconds: Record<string, number>
  /** bookId -> 累计有效阅读秒数 */
  bookSeconds: Record<string, number>
  /** bookId -> 最近阅读时间戳 (ms) */
  bookLastReadAt: Record<string, number>
}

export interface HeatmapCell {
  date: string
  seconds: number
  level: 0 | 1 | 2 | 3 | 4
}

export interface ReadingSummary {
  todaySeconds: number
  weekSeconds: number
  totalSeconds: number
  streakDays: number
  activeDays: number
}

const STORAGE_KEY = 'hpf.readingStats.v1'
const IDLE_TIMEOUT_MS = 60_000
const TICK_INTERVAL_MS = 5_000

const statsVersion = ref(0)

export function formatLocalDateKey(date: Date = new Date()): string {
  const y = date.getFullYear()
  const m = String(date.getMonth() + 1).padStart(2, '0')
  const d = String(date.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

export function loadReadingStats(): ReadingStatsData {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return { dailySeconds: {}, bookSeconds: {}, bookLastReadAt: {} }
    const parsed = JSON.parse(raw) as Partial<ReadingStatsData>
    return {
      dailySeconds: parsed.dailySeconds && typeof parsed.dailySeconds === 'object' ? { ...parsed.dailySeconds } : {},
      bookSeconds: parsed.bookSeconds && typeof parsed.bookSeconds === 'object' ? { ...parsed.bookSeconds } : {},
      bookLastReadAt:
        parsed.bookLastReadAt && typeof parsed.bookLastReadAt === 'object' ? { ...parsed.bookLastReadAt } : {},
    }
  } catch {
    return { dailySeconds: {}, bookSeconds: {}, bookLastReadAt: {} }
  }
}

function saveReadingStats(data: ReadingStatsData): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(data))
  } catch {
    // 忽略存储限制
  }
  statsVersion.value += 1
}

/** 记录一段有效阅读时长（秒），同时更新当日与单书统计。 */
export function recordReadingDuration(bookId: string, seconds: number, now: Date = new Date()): void {
  const sec = Math.floor(seconds)
  if (!bookId || sec <= 0) return
  const data = loadReadingStats()
  const day = formatLocalDateKey(now)
  data.dailySeconds[day] = (data.dailySeconds[day] ?? 0) + sec
  data.bookSeconds[bookId] = (data.bookSeconds[bookId] ?? 0) + sec
  data.bookLastReadAt[bookId] = now.getTime()
  saveReadingStats(data)
}

/** 获取响应式版本号，便于视图自动刷新。 */
export function useReadingStatsVersion(): Ref<number> {
  return statsVersion
}

/** 计算今日、近 7 天、总时长与连续阅读天数（Streak）。 */
export function computeReadingSummary(data: ReadingStatsData, now: Date = new Date()): ReadingSummary {
  const todayKey = formatLocalDateKey(now)
  const todaySeconds = data.dailySeconds[todayKey] ?? 0

  let weekSeconds = 0
  for (let i = 0; i < 7; i++) {
    const d = new Date(now)
    d.setDate(now.getDate() - i)
    weekSeconds += data.dailySeconds[formatLocalDateKey(d)] ?? 0
  }

  let totalSeconds = 0
  let activeDays = 0
  for (const sec of Object.values(data.dailySeconds)) {
    if (sec > 0) {
      totalSeconds += sec
      activeDays += 1
    }
  }

  // 连续阅读天数：从今天（若今天还没读则从昨天起算）向前数连续有阅读记录的天数
  let streakDays = 0
  const cursor = new Date(now)
  if ((data.dailySeconds[todayKey] ?? 0) === 0) {
    cursor.setDate(cursor.getDate() - 1)
  }
  while (true) {
    const key = formatLocalDateKey(cursor)
    if ((data.dailySeconds[key] ?? 0) > 0) {
      streakDays += 1
      cursor.setDate(cursor.getDate() - 1)
    } else {
      break
    }
  }

  return { todaySeconds, weekSeconds, totalSeconds, streakDays, activeDays }
}

/** 生成近 N 周的 GitHub 风格阅读热力图（按周列、每天一格）。 */
export function buildHeatmapCells(data: ReadingStatsData, weeks = 16, now: Date = new Date()): HeatmapCell[] {
  const totalDays = weeks * 7
  const cells: HeatmapCell[] = []
  for (let i = totalDays - 1; i >= 0; i--) {
    const d = new Date(now)
    d.setDate(now.getDate() - i)
    const date = formatLocalDateKey(d)
    const seconds = data.dailySeconds[date] ?? 0
    cells.push({ date, seconds, level: secondsToLevel(seconds) })
  }
  return cells
}

function secondsToLevel(seconds: number): 0 | 1 | 2 | 3 | 4 {
  if (seconds <= 0) return 0
  if (seconds < 600) return 1 // < 10 min
  if (seconds < 1800) return 2 // 10 - 30 min
  if (seconds < 3600) return 3 // 30 - 60 min
  return 4 // >= 60 min
}

export function formatDurationCompact(seconds: number): string {
  const sec = Math.max(0, Math.floor(seconds))
  if (sec < 60) return `${sec}s`
  const mins = Math.floor(sec / 60)
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`
}

/**
 * 防挂机阅读计时器：
 * - 页面切后台（document.hidden）或 pane 未激活时暂停
 * - 超过 60 秒无翻页/指针/键盘活动自动暂停，避免挂机刷时长
 * - 累积满 15 秒或组件卸载时统一落盘
 */
export function useReadingSessionTracker(options: {
  getBookId: () => string
  isActive: () => boolean
}): { markActivity: () => void } {
  let lastActivityAt = Date.now()
  let pendingSeconds = 0
  let timer: ReturnType<typeof setInterval> | null = null

  function markActivity(): void {
    lastActivityAt = Date.now()
  }

  function flush(): void {
    if (pendingSeconds <= 0) return
    const id = options.getBookId()
    const sec = pendingSeconds
    pendingSeconds = 0
    if (id) recordReadingDuration(id, sec)
  }

  function onTick(): void {
    if (typeof document !== 'undefined' && document.hidden) {
      flush()
      return
    }
    if (!options.isActive()) return
    if (Date.now() - lastActivityAt > IDLE_TIMEOUT_MS) {
      flush()
      return
    }
    pendingSeconds += Math.round(TICK_INTERVAL_MS / 1000)
    if (pendingSeconds >= 15) {
      flush()
    }
  }

  function onVisibilityChange(): void {
    if (document.hidden) flush()
    else markActivity()
  }

  onMounted(() => {
    lastActivityAt = Date.now()
    timer = setInterval(onTick, TICK_INTERVAL_MS)
    document.addEventListener('visibilitychange', onVisibilityChange)
  })

  onBeforeUnmount(() => {
    if (timer) clearInterval(timer)
    timer = null
    document.removeEventListener('visibilitychange', onVisibilityChange)
    flush()
  })

  return { markActivity }
}
