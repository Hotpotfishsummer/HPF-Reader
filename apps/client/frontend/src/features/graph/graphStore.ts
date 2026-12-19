import { computed, getCurrentScope, onScopeDispose, ref, shallowRef, type Ref } from 'vue'
import { ApiError } from '../../api/client'
import { getSyncRuntime } from '../sync/runtime'
import type {
  CharacterGraphEdge,
  CharacterGraphNode,
  CharacterGraphResponse,
  CharacterGraphView,
} from './types'

/**
 * 人物关系图谱 store（M6-3：随阅读进度揭示）。
 *
 * 防剧透是本模块的**第一语义**：
 *
 *   图谱只展示「当前已读章节」的子图 —— 一条关系在第 30 章才首次出现，
 *   读者才读到第 10 章时把它画出来，等于直接剧透「这两个人后来认识」。
 *   所以过滤发生在两层：
 *
 *   1. **请求层**：`GET /v1/books/{bookId}/character-graph?maxChapter=N`
 *      让后端只返回前 N 章的数据（后端 M6-1/2 实现）；
 *   2. **客户端层**：`filterGraphByChapter` 再按 maxChapter 过滤一次。
 *      后端不可信 / 数据来自缓存时，这层是最后的闸门 —— 宁可少画，不可剧透。
 *
 *   边的过滤规则：`firstChapter <= maxChapter`；节点只保留「至少被一条
 *   可见边引用」或「自身在已读范围内出场（chapterCount > 0）」的。
 *
 * 空态是**正常情况**而不是错误：后端流水线还没跑完 / 这本书没抽出实体时，
 * 响应是 `{nodes: [], edges: []}`，UI 显示空态文案，不报错。
 */

/**
 * 兼容旧版服务端：若返回数据里尚未包含 `firstProgress`（或响应无 `maxProgress`），
 * 按当前响应内最大 `firstChapter` 归一化补算近似进度（0..1），确保连旧服务端也能按全书进度过滤。
 */
function normalizeLegacyProgress(
  graph: CharacterGraphResponse,
): CharacterGraphResponse {
  if (typeof graph.maxProgress === 'number') return graph
  const nodes = Array.isArray(graph.nodes) ? graph.nodes : []
  const edges = Array.isArray(graph.edges) ? graph.edges : []
  const hasExplicitProgress =
    nodes.some((n) => typeof n.firstProgress === 'number' && n.firstProgress > 0) ||
    edges.some((e) => typeof e.firstProgress === 'number' && e.firstProgress > 0)
  if (hasExplicitProgress) return graph

  let maxCh = 0
  for (const n of nodes) {
    if (n.firstChapter > maxCh) maxCh = n.firstChapter
  }
  for (const e of edges) {
    if (e.firstChapter > maxCh) maxCh = e.firstChapter
  }
  const span = maxCh > 0 ? maxCh + 1 : 1
  return {
    ...graph,
    nodes: nodes.map((n) => ({
      ...n,
      firstProgress: typeof n.firstProgress === 'number' ? n.firstProgress : n.firstChapter / span,
    })),
    edges: edges.map((e) => ({
      ...e,
      firstProgress: typeof e.firstProgress === 'number' ? e.firstProgress : e.firstChapter / span,
    })),
  }
}

/** 纯函数：按全书阅读进度（0..1）过滤图谱（与目录结构彻底解耦，防剧透双闸门核心）。 */
export function filterGraphByProgress(
  graph: CharacterGraphView,
  maxProgress: number,
): CharacterGraphView {
  const nodes = Array.isArray(graph.nodes) ? graph.nodes : []
  const edges = Array.isArray(graph.edges) ? graph.edges : []
  const cutoff = Math.max(0, Math.min(1, maxProgress)) + 1e-5

  // 1. 边：只保留在已读全书进度内首次出现的关系。
  const visibleEdges = edges.filter((e) => (e.firstProgress ?? 0) <= cutoff)

  // 2. 节点：被可见边引用的必须保留；未连接的节点按已在已读范围内出场判断。
  const referenced = new Set<string>()
  for (const e of visibleEdges) {
    referenced.add(e.from)
    referenced.add(e.to)
  }
  const visibleNodes = nodes.filter(
    (n) => referenced.has(n.id) || (n.chapterCount > 0 && (n.firstProgress ?? 0) <= cutoff),
  )

  // 3. 悬挂边防护：两端节点都在可见集合里才保留（后端数据不一致时不崩）。
  const nodeIds = new Set(visibleNodes.map((n) => n.id))
  const safeEdges = visibleEdges.filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to))

  return { nodes: visibleNodes, edges: safeEdges }
}

/** 纯函数：按章节过滤图谱（向后兼容旧单测与旧调用方）。 */
export function filterGraphByChapter(
  graph: CharacterGraphView,
  maxChapter: number,
): CharacterGraphView {
  const nodes = Array.isArray(graph.nodes) ? graph.nodes : []
  const edges = Array.isArray(graph.edges) ? graph.edges : []

  // 1. 边：只保留在已读章节内首次出现的关系。
  const visibleEdges = edges.filter((e) => e.firstChapter <= maxChapter)

  // 2. 节点：被可见边引用的必须保留；未连接的节点按 chapterCount 判断
  //    （chapterCount 是"已读范围内的出场章数"，> 0 即已出场）。
  const referenced = new Set<string>()
  for (const e of visibleEdges) {
    referenced.add(e.from)
    referenced.add(e.to)
  }
  const visibleNodes = nodes.filter((n) => referenced.has(n.id) || n.chapterCount > 0)

  // 3. 悬挂边防护：两端节点都在可见集合里才保留（后端数据不一致时不崩）。
  const nodeIds = new Set(visibleNodes.map((n) => n.id))
  const safeEdges = visibleEdges.filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to))

  return { nodes: visibleNodes, edges: safeEdges }
}

export interface GraphStoreState {
  /** 过滤后的节点（已按 maxChapter 揭示）。 */
  nodes: Ref<CharacterGraphNode[]>
  /** 过滤后的边。 */
  edges: Ref<CharacterGraphEdge[]>
  loading: Ref<boolean>
  /** 错误文案（空串表示无错）。 */
  error: Ref<string>
  /** 404 状态标记（书未同步到云端或服务端尚未升级）。 */
  notFound: Ref<boolean>
  /** 401 / 未登录状态标记（刷新凭据已失效或未登录，需重新登录）。 */
  authError: Ref<boolean>
  /** 是否正在运行 entity_normalize 抽取任务。 */
  generating: Ref<boolean>
  /** 抽取进度 0..100。 */
  generateProgress: Ref<number>
  /** 是否已成功加载过至少一次（区分"还没加载"与"加载了但为空"）。 */
  loaded: Ref<boolean>
  /** 全书范围内是否已有图谱数据（用于在开头尚未有人物出场时提示用户可切换"查看全书"）。 */
  hasFullGraph: Ref<boolean>
  /** 当前过滤用的全书进度上限（0..1，与目录结构无关）。 */
  maxProgress: Ref<number>
  /** 向后兼容别名（旧代码读取）。 */
  maxChapter: Ref<number>
  /** 拉取并应用过滤。 */
  reload: () => Promise<void>
  /** 触发后台 entity_normalize 任务并轮询至完成。 */
  generate: () => Promise<void>
}

interface AiJobDTO {
  id: string
  kind?: string
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'paused'
  progress?: number
  error?: string | null
}

export function useCharacterGraph(
  bookId: () => string,
  currentProgress: () => number,
): GraphStoreState {
  // ★ 原始响应放 shallowRef：节点/边是纯数据，不需要深响应式。
  const raw = shallowRef<CharacterGraphResponse | null>(null)
  const loading = ref(false)
  const error = ref('')
  const notFound = ref(false)
  const authError = ref(false)
  const generating = ref(false)
  const generateProgress = ref(0)
  const loaded = ref(false)
  const hasFullGraph = ref(false)

  const maxProgress = computed(() => {
    const v = currentProgress()
    if (!Number.isFinite(v) || v < 0) return 0
    if (v > 1) return 1
    return v
  })
  const maxChapter = computed(() => Math.round(maxProgress.value * 100))

  const filtered = computed<CharacterGraphView>(() => {
    if (raw.value === null) return { nodes: [], edges: [] }
    return filterGraphByProgress(raw.value, maxProgress.value)
  })
  const nodes = computed(() => filtered.value.nodes)
  const edges = computed(() => filtered.value.edges)

  let disposed = false
  let activeJobId: string | null = null
  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
      activeJobId = null
    })
  }

  function handleRequestError(err: unknown): void {
    if (err instanceof ApiError && err.status === 404) {
      notFound.value = true
      return
    }
    if (err instanceof ApiError && err.status === 401) {
      authError.value = true
      error.value = ''
      return
    }
    error.value = err instanceof Error ? err.message : String(err)
  }

  function hasValidSession(): boolean {
    const runtime = getSyncRuntime()
    runtime.session.syncFromStorage()
    return runtime.session.accessToken !== null
  }

  async function pollJob(id: string, jobId: string): Promise<void> {
    if (activeJobId === jobId) return
    activeJobId = jobId
    generating.value = true
    error.value = ''
    authError.value = false
    try {
      let consecutiveErrors = 0
      // 最多轮询 60 分钟（1800 × 2s），避免长书思考模型未跑完前端就提前中断。
      for (let i = 0; i < 1800; i++) {
        if (disposed || activeJobId !== jobId || bookId() !== id) return
        try {
          const client = getSyncRuntime().client
          const cur = await client.request<AiJobDTO>('/v1/ai/jobs/' + encodeURIComponent(jobId))
          consecutiveErrors = 0
          generateProgress.value = Math.round((cur.progress ?? 0) * 100)
          if (cur.status === 'succeeded') {
            await reload()
            return
          }
          if (cur.status === 'failed' || cur.status === 'canceled' || cur.status === 'paused') {
            throw new Error(cur.error || `Job ${cur.status}`)
          }
        } catch (err) {
          if (err instanceof ApiError && err.status === 404) {
            notFound.value = true
            return
          }
          if (err instanceof ApiError && err.status === 401) {
            authError.value = true
            error.value = ''
            return
          }
          // 若明确拿到任务失败/取消错误，立即抛出；瞬时网络抖动允许最多连续重试 5 次。
          if (err instanceof Error && err.message.startsWith('Job ')) throw err
          consecutiveErrors++
          if (consecutiveErrors >= 5) throw err
        }
        await new Promise((r) => setTimeout(r, 2000))
      }
    } catch (err) {
      handleRequestError(err)
    } finally {
      if (activeJobId === jobId) {
        activeJobId = null
        generating.value = false
      }
    }
  }

  async function findActiveJob(id: string): Promise<AiJobDTO | null> {
    try {
      const client = getSyncRuntime().client
      const jobs = await client.request<AiJobDTO[]>(
        '/v1/ai/jobs?bookId=' + encodeURIComponent(id) + '&limit=10',
      )
      if (!Array.isArray(jobs)) return null
      return (
        jobs.find(
          (j) => j.kind === 'entity_normalize' && (j.status === 'queued' || j.status === 'running'),
        ) ?? null
      )
    } catch {
      return null
    }
  }

  async function reload(): Promise<void> {
    const id = bookId()
    if (id === '') return
    loading.value = true
    error.value = ''
    notFound.value = false
    authError.value = false
    if (!hasValidSession()) {
      raw.value = null
      authError.value = true
      loading.value = false
      return
    }
    try {
      // 同时传 maxProgress（新服务端优先使用，按全书字符占比过滤）与 maxChapter=9999
      // （兼容尚未升级的旧服务端，避免返回 400 maxChapter is required；旧版返回后由客户端按全书进度过滤）。
      const client = getSyncRuntime().client
      const progStr = maxProgress.value.toFixed(4)
      const qs = '?maxProgress=' + encodeURIComponent(progStr) + '&maxChapter=9999'
      const res = await client.request<CharacterGraphResponse>(
        '/v1/books/' + encodeURIComponent(id) + '/character-graph' + qs,
      )
      const normalized = normalizeLegacyProgress({
        bookId: res?.bookId ?? id,
        maxChapter: res?.maxChapter ?? 0,
        maxProgress: res?.maxProgress,
        nodes: Array.isArray(res?.nodes) ? res.nodes : [],
        edges: Array.isArray(res?.edges) ? res.edges : [],
      })
      raw.value = normalized
      loaded.value = true
      if (filtered.value.nodes.length > 0) {
        hasFullGraph.value = true
      } else if (normalized.nodes.length > 0) {
        hasFullGraph.value = true
      } else if (maxProgress.value < 0.9999) {
        // 防剧透探测：仅判断全书是否已生成图谱，不把后期节点放进 raw。
        try {
          const full = await client.request<CharacterGraphResponse>(
            '/v1/books/' + encodeURIComponent(id) + '/character-graph?maxProgress=1&maxChapter=9999',
          )
          hasFullGraph.value = Array.isArray(full?.nodes) && full.nodes.length > 0
        } catch {
          hasFullGraph.value = false
        }
      } else {
        hasFullGraph.value = false
      }
      if (!generating.value) {
        const running = await findActiveJob(id)
        if (running && !disposed && bookId() === id) {
          generateProgress.value = Math.round((running.progress ?? 0) * 100)
          void pollJob(id, running.id)
        }
      }
    } catch (err) {
      raw.value = null
      handleRequestError(err)
    } finally {
      loading.value = false
    }
  }

  async function generate(): Promise<void> {
    const id = bookId()
    if (id === '' || generating.value) return
    generating.value = true
    generateProgress.value = 0
    error.value = ''
    notFound.value = false
    authError.value = false
    if (!hasValidSession()) {
      authError.value = true
      generating.value = false
      return
    }
    try {
      const existing = await findActiveJob(id)
      if (existing) {
        generateProgress.value = Math.round((existing.progress ?? 0) * 100)
        generating.value = false
        await pollJob(id, existing.id)
        return
      }
      const client = getSyncRuntime().client
      const job = await client.request<AiJobDTO>('/v1/ai/jobs', {
        method: 'POST',
        body: JSON.stringify({ kind: 'entity_normalize', bookId: id }),
      })
      generating.value = false
      await pollJob(id, job.id)
    } catch (err) {
      generating.value = false
      handleRequestError(err)
    }
  }

  return {
    nodes,
    edges,
    loading,
    error,
    notFound,
    authError,
    generating,
    generateProgress,
    loaded,
    hasFullGraph,
    maxProgress,
    maxChapter,
    reload,
    generate,
  }
}
