<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ExternalLink,
  Eye,
  EyeOff,
  Maximize,
  Maximize2,
  Minimize2,
  RefreshCw,
  RotateCcw,
  Search,
  SlidersHorizontal,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-vue-next'
import { usePlatform } from '../../../platform'
import {
  VNetworkGraph,
  type Edges,
  type EventHandlers,
  type Nodes,
  type UserConfigs,
  type VNetworkGraphInstance,
} from 'v-network-graph'
import { ForceLayout, type ForceEdgeDatum, type ForceNodeDatum } from 'v-network-graph/lib/force-layout'
import type * as d3ForceType from 'd3-force'
import * as d3Force from 'd3-force'
import 'v-network-graph/lib/style.css'
import { useCharacterGraph } from '../graphStore'
import { fitTextInCircle, type FittedCircleText } from '../nodeLabelLayout'
import { supportsBackgroundAI } from '../../../reader/format'
import type { CharacterGraphEdge, CharacterGraphNode } from '../types'
import type { CharacterGraphRelType } from '../../../api/contract'

/**
 * 人物关系图谱面板（M6-3 + 独立窗口/抽屉双态体验升级）。
 *
 * 核心设计要点：
 * 1. 防剧透是硬语义：仅渲染当前已读章节子图（由 graphStore.filterGraphByChapter 兜底）。
 * 2. 双态响应式排版：独立窗口 / 全屏展开使用舒展字号与右侧停靠式检查器（不遮挡画布）；
 *    阅读器窄抽屉采用紧凑顶栏 + 底部可收起卡片。
 * 3. 防闪烁交互：Hover 引入进入/离开防抖延迟，取消全宽底部跳动栏，配合 Focus Dimming
 *    高亮当前人物关系圈、淡化无关元素。
 * 4. 视觉可读性：自定义人物首字节点、标签圆角底衬防压线、多边自动弧线散开、
 *    筛选特定关系时默认隐藏孤立节点并支持一键切换。
 */

const props = defineProps<{
  bookId: string
  /** 当前全书阅读进度（0..1，useFoliateEngine 的 lastLocation.fraction，完全不依赖目录结构）。 */
  currentProgress: number
  /** 当前书籍格式（PDF/CBZ 等不支持文本抽取的格式明确提示）。 */
  format?: string
  /** 独立窗口模式：默认占满视口且隐藏嵌套放大/新窗口按钮。 */
  standalone?: boolean
}>()

const { t } = useI18n()
const platform = usePlatform()

const isFormatUnsupported = computed(() => !supportsBackgroundAI(props.format))
const formatUnsupportedText = computed(() => {
  const f = (props.format ?? '').trim().toLowerCase()
  if (f === 'pdf') return t('ai.pdfUnsupported')
  return t('ai.epubOnly', { format: f.toUpperCase() })
})

const graphRef = ref<VNetworkGraphInstance>()
const graphInstanceKey = ref(0)

const showAllChapters = ref(props.currentProgress >= 0.9999)
const coreOnly = ref(true)
const expanded = ref(false)
const relTypeFilter = ref<'all' | 'semantic' | CharacterGraphRelType>('all')
const hideUnrelatedWhenFiltered = ref(true)
const detailRelFilter = ref<'all' | 'semantic' | 'cooccur'>('all')

const searchQuery = ref('')
const searchOpen = ref(false)
const displaySettingsOpen = ref(false)

type LabelPlacement = 'inside' | 'below'
type NodeSizePreset = 'compact' | 'normal' | 'large'
type EdgeLabelMode = 'always' | 'focus'

const GRAPH_DISPLAY_STORAGE_KEY = 'hpf.graph.display.v1'

interface GraphDisplayPrefs {
  labelPlacement: LabelPlacement
  nodeSize: NodeSizePreset
  edgeLabelMode: EdgeLabelMode
}

function loadDisplayPrefs(): GraphDisplayPrefs {
  const defaults: GraphDisplayPrefs = {
    labelPlacement: 'inside',
    nodeSize: 'normal',
    edgeLabelMode: 'always',
  }
  try {
    const raw = window.localStorage.getItem(GRAPH_DISPLAY_STORAGE_KEY)
    if (!raw) return defaults
    const parsed = JSON.parse(raw) as Partial<GraphDisplayPrefs>
    return {
      labelPlacement: parsed.labelPlacement === 'below' ? 'below' : 'inside',
      nodeSize:
        parsed.nodeSize === 'compact' || parsed.nodeSize === 'large' ? parsed.nodeSize : 'normal',
      edgeLabelMode: parsed.edgeLabelMode === 'focus' ? 'focus' : 'always',
    }
  } catch {
    return defaults
  }
}

const initialDisplayPrefs = loadDisplayPrefs()
const labelPlacement = ref<LabelPlacement>(initialDisplayPrefs.labelPlacement)
const nodeSize = ref<NodeSizePreset>(initialDisplayPrefs.nodeSize)
const edgeLabelMode = ref<EdgeLabelMode>(initialDisplayPrefs.edgeLabelMode)

watch([labelPlacement, nodeSize, edgeLabelMode], ([lp, ns, elm]) => {
  try {
    window.localStorage.setItem(
      GRAPH_DISPLAY_STORAGE_KEY,
      JSON.stringify({ labelPlacement: lp, nodeSize: ns, edgeLabelMode: elm }),
    )
  } catch {
    // ignore storage quota / privacy mode errors
  }
})

const nodeSizeFactor = computed(() => {
  if (nodeSize.value === 'compact') return 0.85
  if (nodeSize.value === 'large') return 1.22
  return 1
})

const REL_TYPE_COLORS: Record<CharacterGraphRelType, string> = {
  kinship: '#d97706',
  romantic: '#ec4899',
  ally: '#10b981',
  rival: '#ef4444',
  superior: '#8b5cf6',
  other: '#64748b',
  cooccur: '#94a3b8',
}

const REL_TYPE_DIM_COLORS: Record<CharacterGraphRelType, string> = {
  kinship: 'rgba(217, 119, 6, 0.16)',
  romantic: 'rgba(236, 72, 153, 0.16)',
  ally: 'rgba(16, 185, 129, 0.16)',
  rival: 'rgba(239, 68, 68, 0.16)',
  superior: 'rgba(139, 92, 246, 0.16)',
  other: 'rgba(100, 116, 139, 0.16)',
  cooccur: 'rgba(148, 163, 184, 0.10)',
}

const REL_TYPE_SOFT_BG: Record<CharacterGraphRelType, string> = {
  kinship: 'rgba(217, 119, 6, 0.12)',
  romantic: 'rgba(236, 72, 153, 0.12)',
  ally: 'rgba(16, 185, 129, 0.12)',
  rival: 'rgba(239, 68, 68, 0.12)',
  superior: 'rgba(139, 92, 246, 0.12)',
  other: 'rgba(100, 116, 139, 0.12)',
  cooccur: 'rgba(148, 163, 184, 0.14)',
}

const DIRECTED_REL_TYPES = new Set<CharacterGraphRelType>(['superior', 'kinship'])
const REL_TYPE_ORDER: CharacterGraphRelType[] = [
  'kinship',
  'romantic',
  'ally',
  'rival',
  'superior',
  'other',
  'cooccur',
]

function relTypeColor(relType: CharacterGraphRelType): string {
  if (relType === 'cooccur') return 'rgba(148, 163, 184, 0.55)'
  return REL_TYPE_COLORS[relType] ?? REL_TYPE_COLORS.other
}

function relTypeSolidColor(relType: CharacterGraphRelType): string {
  return REL_TYPE_COLORS[relType] ?? REL_TYPE_COLORS.other
}

function relTypeDimColor(relType: CharacterGraphRelType): string {
  return REL_TYPE_DIM_COLORS[relType] ?? REL_TYPE_DIM_COLORS.other
}

function relTypeSoftBg(relType: CharacterGraphRelType): string {
  return REL_TYPE_SOFT_BG[relType] ?? REL_TYPE_SOFT_BG.other
}

function relTypeLabel(relType: CharacterGraphRelType): string {
  return t(`reader.graphRelType.${relType}`)
}

async function openStandaloneWindow(): Promise<void> {
  if (!props.bookId) return
  if (platform.window.openGraphWindow) {
    await platform.window.openGraphWindow(props.bookId, effectiveMaxProgress.value)
    return
  }
  expanded.value = true
}

const isLargeCanvas = computed(() => Boolean(props.standalone) || expanded.value)

function handleKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape') {
    if (displaySettingsOpen.value) {
      displaySettingsOpen.value = false
      return
    }
    if (searchOpen.value) {
      searchOpen.value = false
      return
    }
    if (selectedNodeId.value !== null || selectedEdgeId.value !== null) {
      clearSelection()
      return
    }
    if (expanded.value) {
      expanded.value = false
    }
  }
}

function handleStorageChange(e: StorageEvent): void {
  if (e.key === 'hpf.sync.session.v1' && e.newValue !== null && graph.authError.value) {
    void graph.reload()
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('storage', handleStorageChange)
})

const effectiveMaxProgress = computed(() =>
  showAllChapters.value ? 1 : Math.max(0, Math.min(1, props.currentProgress)),
)
const progressPercent = computed(() => Math.round(effectiveMaxProgress.value * 100))

function formatProgressPct(p?: number): number {
  if (typeof p !== 'number' || !Number.isFinite(p)) return 0
  return Math.max(0, Math.min(100, Math.round(p * 100)))
}

const graph = useCharacterGraph(
  () => props.bookId,
  () => effectiveMaxProgress.value,
)

// 当全书进度变化 ≥ 0.5%（或切换书籍/全书开关）时重新拉取，避免翻单页频繁发请求。
const quantizedProgress = computed(() => Math.round(effectiveMaxProgress.value * 200))

watch(
  () => [props.bookId, quantizedProgress.value] as const,
  (curr, prev) => {
    const id = curr[0]
    const prevId = prev?.[0]
    const progChanged = curr[1] !== prev?.[1]
    if (id !== '' && (id !== prevId || progChanged || !graph.loaded.value)) void graph.reload()
  },
  { immediate: true },
)

/**
 * 第一层节点池（核心模式 vs 全部节点）。
 */
const scopeNodes = computed<CharacterGraphNode[]>(() => {
  const all = graph.nodes.value
  if (!coreOnly.value || all.length <= 16) return all

  const semanticIds = new Set<string>()
  for (const e of graph.edges.value) {
    if (e.relType !== 'cooccur') {
      semanticIds.add(e.from)
      semanticIds.add(e.to)
    }
  }
  const ranked = all
    .slice()
    .sort((a, b) => b.chapterCount - a.chapterCount || a.canonical.localeCompare(b.canonical))
  const limit = isLargeCanvas.value ? 36 : 20
  const picked = new Set<string>(semanticIds)
  for (const n of ranked) {
    if (picked.size >= limit) break
    if (n.chapterCount >= 2 || picked.size < 10) {
      picked.add(n.id)
    }
  }
  return all.filter((n) => picked.has(n.id))
})

/** 当前节点池内去重后的边（抑制与语义边重复的共现虚线），用于统计与二次筛选。 */
const dedupedScopeEdges = computed<CharacterGraphEdge[]>(() => {
  const nodeIds = new Set(scopeNodes.value.map((n) => n.id))
  const inScope = graph.edges.value.filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to))

  const semanticPairs = new Set<string>()
  for (const e of inScope) {
    if (e.relType !== 'cooccur') {
      const pairKey = e.from < e.to ? `${e.from}|${e.to}` : `${e.to}|${e.from}`
      semanticPairs.add(pairKey)
    }
  }
  return inScope.filter((e) => {
    if (e.relType !== 'cooccur') return true
    const pairKey = e.from < e.to ? `${e.from}|${e.to}` : `${e.to}|${e.from}`
    return !semanticPairs.has(pairKey)
  })
})

const hasSemanticEdges = computed(() => graph.edges.value.some((e) => e.relType !== 'cooccur'))

const relTypeCounts = computed<Record<string, number>>(() => {
  const counts: Record<string, number> = { all: dedupedScopeEdges.value.length, semantic: 0 }
  for (const e of dedupedScopeEdges.value) {
    counts[e.relType] = (counts[e.relType] ?? 0) + 1
    if (e.relType !== 'cooccur') {
      counts.semantic = (counts.semantic ?? 0) + 1
    }
  }
  return counts
})

const availableRelTypes = computed<CharacterGraphRelType[]>(() => {
  const present = new Set<CharacterGraphRelType>()
  for (const e of dedupedScopeEdges.value) {
    present.add(e.relType)
  }
  return REL_TYPE_ORDER.filter((rt) => present.has(rt))
})

const displayEdges = computed<CharacterGraphEdge[]>(() => {
  const filteredByType = dedupedScopeEdges.value.filter((e) => {
    if (relTypeFilter.value === 'all') return true
    if (relTypeFilter.value === 'semantic') return e.relType !== 'cooccur'
    return e.relType === relTypeFilter.value
  })

  if (!coreOnly.value || filteredByType.length <= 60) return filteredByType

  const kept = new Map<string, CharacterGraphEdge>()
  const cooccurList: CharacterGraphEdge[] = []
  for (const e of filteredByType) {
    if (e.relType !== 'cooccur') {
      kept.set(e.id, e)
    } else {
      cooccurList.push(e)
    }
  }
  cooccurList.sort((a, b) => b.confidence - a.confidence)
  const degree = new Map<string, number>()
  const maxPerNode = isLargeCanvas.value ? 4 : 3
  const maxTotal = isLargeCanvas.value ? 80 : 48
  let coCount = 0
  for (const e of cooccurList) {
    if (coCount >= maxTotal) break
    const da = degree.get(e.from) ?? 0
    const db = degree.get(e.to) ?? 0
    if (da >= maxPerNode && db >= maxPerNode) continue
    kept.set(e.id, e)
    degree.set(e.from, da + 1)
    degree.set(e.to, db + 1)
    coCount++
  }
  return Array.from(kept.values())
})

const selectedNodeId = ref<string | null>(null)
const selectedEdgeId = ref<string | null>(null)

/** 最终渲染的节点集合：当筛选特定关系且开启「仅看相关人物」时隐藏孤立节点。 */
const displayNodes = computed<CharacterGraphNode[]>(() => {
  if (relTypeFilter.value === 'all' || !hideUnrelatedWhenFiltered.value) {
    return scopeNodes.value
  }
  const connected = new Set<string>()
  for (const e of displayEdges.value) {
    connected.add(e.from)
    connected.add(e.to)
  }
  if (selectedNodeId.value !== null) {
    connected.add(selectedNodeId.value)
  }
  if (connected.size === 0) return scopeNodes.value
  return scopeNodes.value.filter((n) => connected.has(n.id))
})

const maxChapterCount = computed(() => {
  let max = 1
  for (const n of displayNodes.value) {
    if (n.chapterCount > max) max = n.chapterCount
  }
  return max
})

function calcNodeRadius(chapterCount: number, maxCount: number): number {
  const ratio = maxCount > 0 ? Math.min(1, Math.max(0, chapterCount / maxCount)) : 0
  const inside = labelPlacement.value === 'inside'
  const base = isLargeCanvas.value ? (inside ? 24 : 18) : (inside ? 19 : 14)
  const span = isLargeCanvas.value ? (inside ? 14 : 14) : (inside ? 10 : 11)
  return Math.round((base + ratio * span) * nodeSizeFactor.value)
}

function getNodeInitial(name: string): string {
  const trimmed = name.trim()
  if (!trimmed) return '?'
  return trimmed.slice(0, 1).toUpperCase()
}

const nodeMetaMap = computed<
  Map<
    string,
    {
      node: CharacterGraphNode
      ratio: number
      radius: number
      initial: string
      fitted: FittedCircleText
    }
  >
>(() => {
  const map = new Map<
    string,
    {
      node: CharacterGraphNode
      ratio: number
      radius: number
      initial: string
      fitted: FittedCircleText
    }
  >()
  const max = maxChapterCount.value
  for (const n of displayNodes.value) {
    const ratio = max > 0 ? Math.min(1, Math.max(0, n.chapterCount / max)) : 0
    const radius = calcNodeRadius(n.chapterCount, max)
    map.set(n.id, {
      node: n,
      ratio,
      radius,
      initial: getNodeInitial(n.canonical),
      fitted: fitTextInCircle(n.canonical, radius),
    })
  }
  return map
})

/** v-network-graph 的 nodes：Record<id, {name, ...}>。 */
const vngNodes = computed<Nodes>(() => {
  const out: Nodes = {}
  const max = maxChapterCount.value
  for (const n of displayNodes.value) {
    out[n.id] = {
      name: n.canonical,
      chapterCount: n.chapterCount,
      kind: n.kind,
      radius: calcNodeRadius(n.chapterCount, max),
    }
  }
  return out
})

/** v-network-graph 的 edges：Record<id, {source, target, ...}>。 */
const vngEdges = computed<Edges>(() => {
  const out: Edges = {}
  const onlyOnFocus = edgeLabelMode.value === 'focus'
  for (const e of displayEdges.value) {
    const showLabel =
      e.relType !== 'cooccur' && (!onlyOnFocus || (hasActiveFocus.value && isEdgeFocused(e.id)))
    out[e.id] = {
      id: e.id,
      source: e.from,
      target: e.to,
      label: showLabel ? (e.relLabel || relTypeLabel(e.relType)) : undefined,
      dashed: e.relType === 'cooccur',
      directed: DIRECTED_REL_TYPES.has(e.relType),
      relType: e.relType,
      color: relTypeColor(e.relType),
      confidence: e.confidence,
    }
  }
  return out
})

/** 同步双向选中数组给 v-network-graph，使程序选中（搜索/跳转）也渲染选中环。 */
const vngSelectedNodes = computed<string[]>({
  get: () => (selectedNodeId.value !== null ? [selectedNodeId.value] : []),
  set: (ids) => {
    const next = ids.length > 0 ? (ids[0] ?? null) : null
    if (next !== selectedNodeId.value) {
      selectedNodeId.value = next
      if (next !== null) selectedEdgeId.value = null
    }
  },
})

const vngSelectedEdges = computed<string[]>({
  get: () => (selectedEdgeId.value !== null ? [selectedEdgeId.value] : []),
  set: (ids) => {
    const next = ids.length > 0 ? (ids[0] ?? null) : null
    if (next !== selectedEdgeId.value) {
      selectedEdgeId.value = next
      if (next !== null) selectedNodeId.value = null
    }
  },
})

/**
 * 力导向布局（d3-force）：
 * 1. 弹簧力必须命名为 "edge" 以兼容 v-network-graph 内部动态更新（u.force("edge")）；
 * 2. 对多条平行边去重，避免同一对人物间的多条关系把弹簧拉力放大数倍导致节点坍缩；
 * 3. 使用黄金角螺旋初始化坐标 + 强力动态碰撞检测（iterations=5）+ 同步预热 150 步，
 *    让图谱打开与切换筛选时一帧舒展到位、零重叠，告别慢吞吞蠕动。
 */
function deduplicateForceEdges(edges: ForceEdgeDatum[]): ForceEdgeDatum[] {
  const seen = new Set<string>()
  const out: ForceEdgeDatum[] = []
  for (const e of edges) {
    const a = String(e.source)
    const b = String(e.target)
    if (a === b) continue
    const key = a < b ? `${a}|${b}` : `${b}|${a}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ source: a, target: b })
  }
  return out
}

const layoutHandler = new ForceLayout({
  positionFixedByDrag: true,
  positionFixedByClickWithAltKey: true,
  createSimulation: (
    d3: typeof d3ForceType,
    nodes: ForceNodeDatum[],
    edges: ForceEdgeDatum[],
  ) => {
    const large = isLargeCanvas.value
    const goldenAngle = Math.PI * (3 - Math.sqrt(5))
    const initStep = large ? 72 : 48
    nodes.forEach((node, i) => {
      if (node.x === undefined || node.y === undefined || (node.x === 0 && node.y === 0)) {
        const r = initStep * Math.sqrt(i + 1)
        const theta = i * goldenAngle
        node.x = r * Math.cos(theta)
        node.y = r * Math.sin(theta)
      }
    })

    const uniqueEdges = deduplicateForceEdges(edges)
    const linkForce = d3Force
      .forceLink<ForceNodeDatum, ForceEdgeDatum>(uniqueEdges)
      .id((d) => d.id)
      .distance(large ? 220 : 150)
      .strength(0.35)

    const sim = d3
      .forceSimulation(nodes)
      .force('edge', linkForce)
      .force('charge', d3Force.forceManyBody().strength(large ? -1150 : -580).distanceMax(680))
      .force(
        'collide',
        d3Force
          .forceCollide<ForceNodeDatum>((d) => {
            const radius = nodeMetaMap.value.get(d.id)?.radius ?? (large ? 28 : 22)
            return radius * 1.45 + (large ? 22 : 14)
          })
          .strength(1)
          .iterations(5),
      )
      .force('x', d3Force.forceX(0).strength(0.06))
      .force('y', d3Force.forceY(0).strength(0.06))
      .alphaDecay(0.05)

    // 同步预热 150 步：打开即舒展到位且零重叠
    sim.stop()
    for (let i = 0; i < 150; i++) {
      sim.tick()
    }
    sim.alpha(0.06).restart()
    return sim
  },
})

/** 数据集/筛选切换时重建仿真并自动适配视野，确保每次都以完整预热展开。 */
const layoutSignature = computed(() =>
  displayNodes.value
    .map((n) => n.id)
    .slice()
    .sort()
    .join(',') +
  '|' +
  relTypeFilter.value +
  '|' +
  nodeSize.value,
)

watch(layoutSignature, (sig, prev) => {
  if (!sig || sig === prev) return
  if (displayNodes.value.length === 0) return
  graphInstanceKey.value += 1
  void nextTick(() => {
    setTimeout(() => {
      void graphRef.value?.fitToContents()
    }, 60)
  })
})

/**
 * 防抖 Hover 状态管理：
 * - 进入延迟（120ms，若已有 hover 目标则 60ms 平滑切换）
 * - 离开延迟（180ms），鼠标滑过节点/边缝隙不再反复闪现关闭。
 */
const hoveredNodeId = ref<string | null>(null)
const hoveredEdgeId = ref<string | null>(null)
let hoverEnterTimer: ReturnType<typeof setTimeout> | null = null
let hoverLeaveTimer: ReturnType<typeof setTimeout> | null = null

function clearHoverTimers(): void {
  if (hoverEnterTimer !== null) {
    clearTimeout(hoverEnterTimer)
    hoverEnterTimer = null
  }
  if (hoverLeaveTimer !== null) {
    clearTimeout(hoverLeaveTimer)
    hoverLeaveTimer = null
  }
}

function scheduleHoverNode(nodeId: string): void {
  if (hoverLeaveTimer !== null) {
    clearTimeout(hoverLeaveTimer)
    hoverLeaveTimer = null
  }
  if (hoveredNodeId.value === nodeId && hoveredEdgeId.value === null) return
  if (hoverEnterTimer !== null) clearTimeout(hoverEnterTimer)
  const delay = hoveredNodeId.value !== null || hoveredEdgeId.value !== null ? 60 : 120
  hoverEnterTimer = setTimeout(() => {
    hoveredNodeId.value = nodeId
    hoveredEdgeId.value = null
    hoverEnterTimer = null
  }, delay)
}

function scheduleHoverEdge(edgeId: string): void {
  if (hoverLeaveTimer !== null) {
    clearTimeout(hoverLeaveTimer)
    hoverLeaveTimer = null
  }
  if (hoveredEdgeId.value === edgeId && hoveredNodeId.value === null) return
  if (hoverEnterTimer !== null) clearTimeout(hoverEnterTimer)
  const delay = hoveredNodeId.value !== null || hoveredEdgeId.value !== null ? 60 : 120
  hoverEnterTimer = setTimeout(() => {
    hoveredEdgeId.value = edgeId
    hoveredNodeId.value = null
    hoverEnterTimer = null
  }, delay)
}

function scheduleHoverClear(kind: 'node' | 'edge', targetId: string): void {
  if (hoverEnterTimer !== null) {
    clearTimeout(hoverEnterTimer)
    hoverEnterTimer = null
  }
  if (hoverLeaveTimer !== null) clearTimeout(hoverLeaveTimer)
  hoverLeaveTimer = setTimeout(() => {
    if (kind === 'node' && hoveredNodeId.value === targetId) {
      hoveredNodeId.value = null
    } else if (kind === 'edge' && hoveredEdgeId.value === targetId) {
      hoveredEdgeId.value = null
    }
    hoverLeaveTimer = null
  }, 180)
}

function resetHoverImmediate(): void {
  clearHoverTimers()
  hoveredNodeId.value = null
  hoveredEdgeId.value = null
}

onBeforeUnmount(() => {
  clearHoverTimers()
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('storage', handleStorageChange)
})

/** Focus Dimming：悬停或选中节点/边时，聚焦直接关联的子图，淡化其余元素。 */
const activeFocusNodeId = computed(() => hoveredNodeId.value ?? selectedNodeId.value)
const activeFocusEdgeId = computed(() => hoveredEdgeId.value ?? selectedEdgeId.value)
const hasActiveFocus = computed(
  () => activeFocusNodeId.value !== null || activeFocusEdgeId.value !== null,
)

const focusedEdgeIds = computed<Set<string>>(() => {
  const set = new Set<string>()
  if (activeFocusEdgeId.value !== null) {
    set.add(activeFocusEdgeId.value)
    return set
  }
  const nodeId = activeFocusNodeId.value
  if (nodeId === null) return set
  for (const e of displayEdges.value) {
    if (e.from === nodeId || e.to === nodeId) {
      set.add(e.id)
    }
  }
  return set
})

const focusedNodeIds = computed<Set<string>>(() => {
  const set = new Set<string>()
  if (activeFocusEdgeId.value !== null) {
    const edge = displayEdges.value.find((e) => e.id === activeFocusEdgeId.value)
    if (edge) {
      set.add(edge.from)
      set.add(edge.to)
    }
    return set
  }
  const nodeId = activeFocusNodeId.value
  if (nodeId === null) return set
  set.add(nodeId)
  for (const e of displayEdges.value) {
    if (e.from === nodeId) set.add(e.to)
    else if (e.to === nodeId) set.add(e.from)
  }
  return set
})

function isNodeDimmed(nodeId: string): boolean {
  if (!hasActiveFocus.value) return false
  return !focusedNodeIds.value.has(nodeId)
}

function isEdgeFocused(edgeId?: string): boolean {
  if (!edgeId) return false
  return focusedEdgeIds.value.has(edgeId)
}

const configs = computed<UserConfigs>(() => ({
  view: {
    panEnabled: true,
    zoomEnabled: true,
    minZoomLevel: 0.25,
    maxZoomLevel: 4,
    fitContentMargin: isLargeCanvas.value ? 48 : 24,
    autoPanAndZoomOnLoad: 'fit-content',
    layoutHandler,
  },
  node: {
    normal: {
      type: 'circle',
      radius: (node) => (node as { radius?: number }).radius ?? (isLargeCanvas.value ? 20 : 16),
      color: 'var(--color-surface-raised)',
      strokeColor: 'var(--color-accent)',
      strokeWidth: 1.8,
    },
    hover: {
      color: 'var(--color-surface-raised)',
      strokeWidth: 2.6,
    },
    selected: {
      strokeWidth: 3,
    },
    focusring: {
      visible: true,
      width: 3,
      padding: 4,
      color: 'var(--color-accent)',
    },
    zOrder: {
      enabled: true,
      bringToFrontOnHover: true,
      bringToFrontOnSelected: true,
    },
    selectable: true,
    label: {
      visible: labelPlacement.value === 'below',
      fontSize: isLargeCanvas.value ? 13 : 11,
      color: 'var(--color-text-primary)',
      direction: 'south',
      margin: 6,
      background: {
        visible: true,
        color: 'var(--color-surface)',
        padding: { vertical: 2, horizontal: 6 },
        borderRadius: 6,
      },
    },
  },
  edge: {
    type: 'curve',
    gap: isLargeCanvas.value ? 22 : 14,
    summarize: false,
    normal: {
      width: (edge) => {
        const e = edge as { id?: string; confidence?: number; dashed?: boolean }
        if (hasActiveFocus.value) {
          if (isEdgeFocused(e.id)) return e.dashed ? 2 : 2.6
          return 1
        }
        return e.dashed ? 1.1 : 1.3 + (e.confidence ?? 0.3) * 1.1
      },
      color: (edge) => {
        const e = edge as { id?: string; relType?: CharacterGraphRelType; dashed?: boolean; color?: string }
        const rt = e.relType ?? 'other'
        if (hasActiveFocus.value) {
          if (isEdgeFocused(e.id)) {
            return rt === 'cooccur' ? 'var(--color-accent)' : relTypeSolidColor(rt)
          }
          return relTypeDimColor(rt)
        }
        return e.color ?? (e.dashed ? 'rgba(148, 163, 184, 0.45)' : 'var(--color-border-subtle)')
      },
      dasharray: (edge) => ((edge as { dashed?: boolean }).dashed ? '4 4' : '0'),
    },
    hover: {
      color: (edge) => {
        const rt = (edge as { relType?: CharacterGraphRelType }).relType ?? 'other'
        return rt === 'cooccur' ? 'var(--color-accent)' : relTypeSolidColor(rt)
      },
      width: 3,
    },
    selected: {
      color: 'var(--color-accent)',
      width: 3.2,
    },
    selectable: true,
    zOrder: {
      enabled: true,
      bringToFrontOnHover: true,
      bringToFrontOnSelected: true,
    },
    label: {
      fontSize: isLargeCanvas.value ? 11 : 10,
      color: 'var(--color-text-secondary)',
      margin: 3,
      padding: 3,
      background: {
        visible: true,
        color: 'var(--color-surface)',
        padding: { vertical: 1, horizontal: 5 },
        borderRadius: 4,
      },
    },
    marker: {
      target: {
        type: ([edge]) => ((edge as { directed?: boolean }).directed ? 'arrow' : 'none'),
        width: 5,
        height: 5,
      },
    },
  },
}))

/** 选中节点与边详情。 */
const selectedNode = computed<CharacterGraphNode | null>(() => {
  if (selectedNodeId.value === null) return null
  return graph.nodes.value.find((n) => n.id === selectedNodeId.value) ?? null
})

const selectedEdge = computed<CharacterGraphEdge | null>(() => {
  if (selectedEdgeId.value === null) return null
  return graph.edges.value.find((e) => e.id === selectedEdgeId.value) ?? null
})

const hasInspectorOpen = computed(
  () => selectedNode.value !== null || selectedEdge.value !== null,
)

/** 选中节点的关系列表（语义关系优先，再按置信度降序）。 */
const selectedAllRels = computed<CharacterGraphEdge[]>(() => {
  if (selectedNodeId.value === null) return []
  return graph.edges.value
    .filter((e) => e.from === selectedNodeId.value || e.to === selectedNodeId.value)
    .slice()
    .sort((a, b) => {
      const aSem = a.relType !== 'cooccur' ? 1 : 0
      const bSem = b.relType !== 'cooccur' ? 1 : 0
      if (aSem !== bSem) return bSem - aSem
      return b.confidence - a.confidence
    })
})

const selectedSemanticCount = computed(
  () => selectedAllRels.value.filter((e) => e.relType !== 'cooccur').length,
)
const selectedCooccurCount = computed(
  () => selectedAllRels.value.filter((e) => e.relType === 'cooccur').length,
)

const selectedRels = computed<CharacterGraphEdge[]>(() => {
  if (detailRelFilter.value === 'all') return selectedAllRels.value
  if (detailRelFilter.value === 'semantic') {
    return selectedAllRels.value.filter((e) => e.relType !== 'cooccur')
  }
  return selectedAllRels.value.filter((e) => e.relType === 'cooccur')
})

const hoveredNode = computed<CharacterGraphNode | null>(() => {
  if (hoveredNodeId.value === null) return null
  return graph.nodes.value.find((n) => n.id === hoveredNodeId.value) ?? null
})

const hoveredEdge = computed<CharacterGraphEdge | null>(() => {
  if (hoveredEdgeId.value === null) return null
  return graph.edges.value.find((e) => e.id === hoveredEdgeId.value) ?? null
})

const hoveredNodeRelCount = computed(() => {
  if (hoveredNodeId.value === null) return 0
  return graph.edges.value.filter(
    (e) => e.from === hoveredNodeId.value || e.to === hoveredNodeId.value,
  ).length
})

const selectedAliases = computed<string[]>(() => selectedNode.value?.aliases ?? [])

/**
 * 底部轻提示浮窗显示策略：
 * - 悬停边时展示简洁关系摘要；
 * - 悬停节点时，仅当未选中任何节点（或悬停的是不同节点且未占满窄抽屉）时展示轻量名片，避免遮挡与闪烁。
 */
const showHoverEdgeToast = computed(() => hoveredEdge.value !== null)
const showHoverNodeToast = computed(() => {
  if (hoveredNode.value === null || hoveredEdge.value !== null) return false
  if (selectedNodeId.value === hoveredNode.value.id) return false
  if (!isLargeCanvas.value && hasInspectorOpen.value) return false
  return true
})

/** 搜索匹配人物列表（支持 canonical 与 aliases）。 */
const searchResults = computed<CharacterGraphNode[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return []
  return graph.nodes.value
    .filter((n) => {
      if (n.canonical.toLowerCase().includes(q)) return true
      return (n.aliases ?? []).some((a) => a.toLowerCase().includes(q))
    })
    .slice()
    .sort((a, b) => b.chapterCount - a.chapterCount)
    .slice(0, 8)
})

function selectNodeById(nodeId: string): void {
  // 若目标节点被核心过滤或孤立隐藏过滤掉，则自动放开以保证可见
  const inScope = scopeNodes.value.some((n) => n.id === nodeId)
  if (!inScope && coreOnly.value) {
    coreOnly.value = false
  }
  selectedNodeId.value = nodeId
  selectedEdgeId.value = null
  detailRelFilter.value = 'all'
  resetHoverImmediate()
  searchOpen.value = false
}

function selectSearchResult(node: CharacterGraphNode): void {
  searchQuery.value = ''
  selectNodeById(node.id)
}

function handleSearchEnter(): void {
  const first = searchResults.value[0]
  if (first) {
    selectSearchResult(first)
  }
}

function clearSelection(): void {
  selectedNodeId.value = null
  selectedEdgeId.value = null
}

function handleZoomIn(): void {
  graphRef.value?.zoomIn()
}

function handleZoomOut(): void {
  graphRef.value?.zoomOut()
}

function handleFitView(): void {
  void graphRef.value?.fitToContents()
}

function handleResetLayout(): void {
  resetHoverImmediate()
  graphInstanceKey.value += 1
  void nextTick(() => {
    setTimeout(() => {
      void graphRef.value?.fitToContents()
    }, 180)
  })
}

function edgeLabelText(e: CharacterGraphEdge): string {
  if (e.relLabel) return e.relLabel
  return relTypeLabel(e.relType)
}

function peerId(e: CharacterGraphEdge, selfId: string): string {
  return e.from === selfId ? e.to : e.from
}

function relationDirectionArrow(e: CharacterGraphEdge, selfId: string): string {
  if (!DIRECTED_REL_TYPES.has(e.relType)) return ''
  return e.from === selfId ? '→' : '←'
}

function peerName(e: CharacterGraphEdge, selfId: string): string {
  return nodeName(peerId(e, selfId))
}

function nodeName(id: string): string {
  return graph.nodes.value.find((n) => n.id === id)?.canonical ?? id
}

const eventHandlers: EventHandlers = {
  'node:click': ({ node }) => {
    selectedNodeId.value = node
    selectedEdgeId.value = null
    detailRelFilter.value = 'all'
    resetHoverImmediate()
  },
  'edge:click': ({ edge }) => {
    if (edge) {
      selectedEdgeId.value = edge
      selectedNodeId.value = null
      resetHoverImmediate()
    }
  },
  'view:click': () => {
    clearSelection()
    searchOpen.value = false
    displaySettingsOpen.value = false
  },
  'node:pointerover': ({ node }) => {
    scheduleHoverNode(node)
  },
  'node:pointerout': ({ node }) => {
    scheduleHoverClear('node', node)
  },
  'edge:pointerover': ({ edge }) => {
    if (edge) scheduleHoverEdge(edge)
  },
  'edge:pointerout': ({ edge }) => {
    if (edge) scheduleHoverClear('edge', edge)
  },
}

const isEmpty = computed(
  () => graph.loaded.value && !graph.loading.value && graph.nodes.value.length === 0,
)
</script>

<template>
  <Teleport to="body" :disabled="!expanded || Boolean(props.standalone)">
    <div
      v-if="expanded && !props.standalone"
      class="fixed inset-0 z-40 bg-black/55 backdrop-blur-[2px]"
      @click="expanded = false"
    />
    <div
      data-testid="character-graph-panel"
      :class="
        props.standalone
          ? 'flex h-full w-full flex-col bg-[var(--color-surface)]'
          : expanded
            ? 'fixed inset-4 z-50 flex flex-col overflow-hidden rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] shadow-2xl'
            : 'flex h-full flex-col bg-[var(--color-surface)]'
      "
    >
      <!-- 顶部主工具栏 -->
      <header
        :class="[
          'shrink-0 border-b border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/80 backdrop-blur-sm',
          isLargeCanvas ? 'px-5 py-3' : 'px-3 py-2',
        ]"
      >
        <div class="flex flex-wrap items-center justify-between gap-2.5">
          <!-- 左侧：进度状态 + 规模统计 -->
          <div class="flex min-w-0 items-center gap-2.5">
            <span
              data-testid="graph-progress"
              :class="[
                'truncate font-semibold text-[var(--color-text-primary)]',
                isLargeCanvas ? 'text-sm' : 'text-xs',
              ]"
            >
              {{
                showAllChapters
                  ? t('reader.graphShowAll')
                  : t('reader.graphProgress', { n: progressPercent })
              }}
            </span>
            <span
              v-if="displayNodes.length > 0"
              :class="[
                'shrink-0 rounded-full bg-[var(--color-surface-sunken)] px-2.5 py-0.5 font-medium text-[var(--color-text-secondary)]',
                isLargeCanvas ? 'text-xs' : 'text-[11px]',
              ]"
            >
              {{ t('reader.graphSummary', { nodes: displayNodes.length, edges: displayEdges.length }) }}
            </span>
          </div>

          <!-- 右侧：搜索框 + 分段模式控制 + 重新分析 + 窗口按钮 -->
          <div class="flex flex-wrap items-center gap-2">
            <!-- 人物快速搜索（大画布常驻） -->
            <div v-if="isLargeCanvas && graph.nodes.value.length > 0" class="relative">
              <div
                class="flex items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-2.5 py-1 text-xs transition focus-within:border-[var(--color-accent)]"
              >
                <Search aria-hidden="true" class="h-3.5 w-3.5 shrink-0 text-[var(--color-text-tertiary)]" />
                <input
                  v-model="searchQuery"
                  type="text"
                  data-testid="graph-search-input"
                  :placeholder="t('reader.graphSearchPlaceholder')"
                  class="w-36 bg-transparent text-xs text-[var(--color-text-primary)] placeholder:text-[var(--color-text-tertiary)] focus:outline-none sm:w-44"
                  @focus="searchOpen = true"
                  @keydown.enter.prevent="handleSearchEnter"
                />
                <button
                  v-if="searchQuery"
                  type="button"
                  class="text-[var(--color-text-tertiary)] hover:text-[var(--color-text-primary)]"
                  @click="searchQuery = ''; searchOpen = false"
                >
                  <X aria-hidden="true" class="h-3.5 w-3.5" />
                </button>
              </div>
              <div
                v-if="searchOpen && searchQuery.trim().length > 0"
                class="absolute right-0 top-full z-30 mt-1.5 w-64 overflow-hidden rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] shadow-xl"
              >
                <ul v-if="searchResults.length > 0" class="max-h-64 divide-y divide-[var(--color-border-subtle)]/60 overflow-y-auto py-1">
                  <li v-for="item in searchResults" :key="item.id">
                    <button
                      type="button"
                      class="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs transition hover:bg-[var(--color-surface-sunken)]"
                      @click="selectSearchResult(item)"
                    >
                      <div class="min-w-0">
                        <p class="truncate font-medium text-[var(--color-text-primary)]">{{ item.canonical }}</p>
                        <p
                          v-if="(item.aliases ?? []).length > 0"
                          class="truncate text-[11px] text-[var(--color-text-tertiary)]"
                        >
                          {{ (item.aliases ?? []).slice(0, 3).join('、') }}
                        </p>
                      </div>
                      <span class="shrink-0 text-[11px] text-[var(--color-text-tertiary)]">
                        {{ t('reader.graphChapterCount', { n: item.chapterCount }) }}
                      </span>
                    </button>
                  </li>
                </ul>
                <p v-else class="px-3 py-3 text-center text-xs text-[var(--color-text-tertiary)]">
                  {{ t('reader.graphSearchEmpty') }}
                </p>
              </div>
            </div>

            <!-- 核心 / 全部节点切换 -->
            <div
              v-if="graph.nodes.value.length > 16"
              class="inline-flex rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5"
            >
              <button
                type="button"
                data-testid="graph-toggle-core"
                :class="[
                  'rounded-md font-medium transition',
                  isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-0.5 text-[11px]',
                  coreOnly
                    ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                    : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                ]"
                @click="coreOnly = true"
              >
                {{ t('reader.graphCoreOnly') }}
              </button>
              <button
                type="button"
                :class="[
                  'rounded-md font-medium transition',
                  isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-0.5 text-[11px]',
                  !coreOnly
                    ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                    : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                ]"
                @click="coreOnly = false"
              >
                {{ t('reader.graphAllNodes') }}
              </button>
            </div>

            <!-- 仅看已读 / 查看全书切换 -->
            <div
              v-if="props.bookId !== ''"
              class="inline-flex rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5"
            >
              <button
                type="button"
                :class="[
                  'rounded-md font-medium transition',
                  isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-0.5 text-[11px]',
                  !showAllChapters
                    ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                    : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                ]"
                @click="showAllChapters = false"
              >
                {{ t('reader.graphSpoilerFree') }}
              </button>
              <button
                type="button"
                data-testid="graph-toggle-all"
                :class="[
                  'rounded-md font-medium transition',
                  isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-0.5 text-[11px]',
                  showAllChapters
                    ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                    : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                ]"
                @click="showAllChapters = true"
              >
                {{ t('reader.graphShowAll') }}
              </button>
            </div>

            <!-- 生成状态 / 重新分析 -->
            <span
              v-if="graph.generating.value"
              :class="[
                'inline-flex items-center gap-1.5 rounded-lg bg-[var(--color-accent)]/10 px-2.5 py-1 font-medium text-[var(--color-accent)]',
                isLargeCanvas ? 'text-xs' : 'text-[11px]',
              ]"
            >
              <RefreshCw aria-hidden="true" class="h-3.5 w-3.5 animate-spin" />
              {{ t('reader.graphGenerating', { n: graph.generateProgress.value }) }}
            </span>
            <span
              v-else-if="graph.loading.value"
              :class="['text-[var(--color-text-tertiary)]', isLargeCanvas ? 'text-xs' : 'text-[11px]']"
            >
              {{ t('ai.loading') }}
            </span>
            <button
              v-else-if="graph.nodes.value.length > 0 && !isFormatUnsupported"
              type="button"
              data-testid="graph-regenerate"
              :class="[
                'inline-flex items-center gap-1.5 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] font-medium text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]',
                isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-1 text-[11px]',
              ]"
              @click="graph.generate()"
            >
              <RefreshCw aria-hidden="true" class="h-3.5 w-3.5" />
              {{ t('reader.graphRegenerate') }}
            </button>

            <!-- 独立窗口 / 全屏展开按钮（仅内嵌态显示） -->
            <button
              v-if="!props.standalone && props.bookId !== ''"
              type="button"
              data-testid="graph-open-window"
              :aria-label="t('reader.graphOpenWindow')"
              :title="t('reader.graphOpenWindow')"
              class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
              @click="openStandaloneWindow()"
            >
              <ExternalLink aria-hidden="true" class="h-3.5 w-3.5" />
            </button>
            <button
              v-if="!props.standalone"
              type="button"
              data-testid="graph-toggle-expand"
              :aria-label="expanded ? t('reader.graphCollapse') : t('reader.graphExpand')"
              :title="expanded ? t('reader.graphCollapse') : t('reader.graphExpand')"
              class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
              @click="expanded = !expanded"
            >
              <Minimize2 v-if="expanded" aria-hidden="true" class="h-3.5 w-3.5" />
              <Maximize2 v-else aria-hidden="true" class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>

        <!-- 第二行：关系类型筛选胶囊与孤立节点控制 -->
        <div
          v-if="hasSemanticEdges && !isEmpty"
          data-testid="graph-reltype-filters"
          :class="[
            'flex flex-wrap items-center justify-between gap-2',
            isLargeCanvas ? 'mt-2.5' : 'mt-2',
          ]"
        >
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              :class="[
                'inline-flex items-center gap-1.5 rounded-full border font-medium transition',
                isLargeCanvas ? 'px-3 py-1 text-xs' : 'px-2.5 py-0.5 text-[11px]',
                relTypeFilter === 'all'
                  ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
                  : 'border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
              ]"
              @click="relTypeFilter = 'all'"
            >
              <span>{{ t('reader.graphFilterAll') }}</span>
              <span class="opacity-65">{{ relTypeCounts.all ?? 0 }}</span>
            </button>
            <button
              type="button"
              :class="[
                'inline-flex items-center gap-1.5 rounded-full border font-medium transition',
                isLargeCanvas ? 'px-3 py-1 text-xs' : 'px-2.5 py-0.5 text-[11px]',
                relTypeFilter === 'semantic'
                  ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
                  : 'border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
              ]"
              @click="relTypeFilter = 'semantic'"
            >
              <span>{{ t('reader.graphFilterSemantic') }}</span>
              <span class="opacity-65">{{ relTypeCounts.semantic ?? 0 }}</span>
            </button>
            <button
              v-for="rt in availableRelTypes"
              :key="rt"
              type="button"
              :class="[
                'inline-flex items-center gap-1.5 rounded-full border font-medium transition',
                isLargeCanvas ? 'px-3 py-1 text-xs' : 'px-2.5 py-0.5 text-[11px]',
                relTypeFilter === rt
                  ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
                  : 'border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
              ]"
              @click="relTypeFilter = rt"
            >
              <span
                class="inline-block h-2 w-2 shrink-0 rounded-full"
                :style="{ backgroundColor: relTypeSolidColor(rt) }"
              />
              <span>{{ relTypeLabel(rt) }}</span>
              <span class="opacity-65">{{ relTypeCounts[rt] ?? 0 }}</span>
            </button>
          </div>

          <!-- 筛选非全部时，允许切换是否隐藏无关孤立人物 -->
          <button
            v-if="relTypeFilter !== 'all'"
            type="button"
            data-testid="graph-toggle-unrelated"
            :class="[
              'inline-flex shrink-0 items-center gap-1.5 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface)] font-medium text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]',
              isLargeCanvas ? 'px-2.5 py-1 text-xs' : 'px-2 py-0.5 text-[11px]',
            ]"
            @click="hideUnrelatedWhenFiltered = !hideUnrelatedWhenFiltered"
          >
            <EyeOff v-if="hideUnrelatedWhenFiltered" aria-hidden="true" class="h-3.5 w-3.5" />
            <Eye v-else aria-hidden="true" class="h-3.5 w-3.5" />
            {{ hideUnrelatedWhenFiltered ? t('reader.graphHideUnrelated') : t('reader.graphShowUnrelated') }}
          </button>
        </div>
      </header>

      <!-- 状态提示条（格式不支持 / 不可用 / 登录失效 / 错误） -->
      <div v-if="isFormatUnsupported || props.bookId === '' || graph.notFound.value || graph.authError.value || graph.error.value" class="shrink-0 px-4 pt-3">
        <p
          v-if="isFormatUnsupported"
          data-testid="graph-format-hint"
          class="rounded-lg bg-warning/15 px-3 py-2.5 text-xs leading-relaxed text-warning-fg"
        >
          {{ formatUnsupportedText }}
        </p>

        <p
          v-else-if="props.bookId === '' || graph.notFound.value"
          data-testid="graph-not-found"
          class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-3 py-2.5 text-xs leading-relaxed text-[var(--color-text-secondary)]"
        >
          {{ t('reader.graphNotAvailable') }}
        </p>

        <div
          v-else-if="graph.authError.value"
          data-testid="graph-auth-error"
          class="flex items-center justify-between gap-2 rounded-lg border border-danger/20 bg-danger/10 px-3 py-2.5 text-xs text-danger-fg"
        >
          <span>{{ t('reader.graphAuthExpired') }}</span>
          <button
            type="button"
            data-testid="graph-retry-auth"
            class="shrink-0 rounded-md border border-danger/30 px-2.5 py-1 text-xs font-medium hover:bg-danger/10"
            @click="graph.reload()"
          >
            {{ t('reader.graphRetry') }}
          </button>
        </div>

        <p
          v-else-if="graph.error.value"
          data-testid="graph-error"
          class="rounded-lg border border-danger/20 bg-danger/10 px-3 py-2 text-xs text-danger-fg"
        >
          {{ graph.error.value }}
        </p>
      </div>

      <!-- 空态：区分「封面/序言暂无人名但全书已有图谱」与「尚未生成图谱」 -->
      <div
        v-if="isEmpty"
        data-testid="graph-empty"
        class="flex flex-1 flex-col items-center justify-center gap-4 px-6 py-10 text-center text-sm leading-relaxed text-[var(--color-text-secondary)]"
      >
        <template v-if="graph.hasFullGraph.value && !showAllChapters">
          <p class="max-w-md">{{ t('reader.graphEmptyChapterWithFull', { n: progressPercent }) }}</p>
          <div class="flex flex-wrap items-center justify-center gap-2.5">
            <button
              type="button"
              data-testid="graph-view-full-book"
              class="rounded-lg bg-[var(--color-accent)] px-4 py-2 text-xs font-medium text-white shadow-sm transition hover:opacity-90"
              @click="showAllChapters = true"
            >
              {{ t('reader.graphViewFullBook') }}
            </button>
            <button
              type="button"
              data-testid="graph-regenerate-empty"
              :disabled="graph.generating.value"
              class="rounded-lg border border-[var(--color-border-subtle)] px-4 py-2 text-xs font-medium text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] disabled:opacity-50"
              @click="graph.generate()"
            >
              {{ t('reader.graphRegenerate') }}
            </button>
          </div>
        </template>
        <template v-else>
          <p class="max-w-md">{{ t('reader.graphEmpty') }}</p>
          <button
            type="button"
            data-testid="graph-generate"
            :disabled="graph.generating.value || isFormatUnsupported"
            class="rounded-lg bg-[var(--color-accent)] px-4 py-2 text-xs font-medium text-white shadow-sm transition hover:opacity-90 disabled:opacity-50"
            @click="graph.generate()"
          >
            {{
              graph.generating.value
                ? t('reader.graphGenerating', { n: graph.generateProgress.value })
                : t('reader.graphGenerate')
            }}
          </button>
        </template>
      </div>

      <!-- 主体工作区：画布 + 停靠式检查器（大屏并排 / 窄抽屉底部卡片） -->
      <div v-else class="relative flex min-h-0 flex-1 overflow-hidden">
        <!-- 图谱画布容器（带极淡点阵背景） -->
        <div class="graph-canvas-bg relative min-h-0 min-w-0 flex-1">
          <VNetworkGraph
            v-if="displayNodes.length > 0"
            :key="graphInstanceKey"
            ref="graphRef"
            v-model:selected-nodes="vngSelectedNodes"
            v-model:selected-edges="vngSelectedEdges"
            class="h-full w-full"
            :nodes="vngNodes"
            :edges="vngEdges"
            :configs="configs"
            :event-handlers="eventHandlers"
          >
            <!-- 自定义精致人物节点：默认圆内自适应全名（可配置切换回圆下方显示）+ Focus Dimming -->
            <template #override-node="{ nodeId, scale, config }">
              <g
                class="graph-node-group"
                :style="{ opacity: isNodeDimmed(nodeId) ? 0.22 : 1 }"
              >
                <circle
                  :r="config.radius * scale"
                  :fill="
                    selectedNodeId === nodeId
                      ? 'var(--color-accent)'
                      : (nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55
                        ? 'var(--color-surface-raised)'
                        : 'var(--color-surface-sunken)'
                  "
                  :stroke="
                    selectedNodeId === nodeId || hoveredNodeId === nodeId
                      ? 'var(--color-accent)'
                      : (nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55
                        ? 'var(--color-accent)'
                        : 'var(--color-border-subtle)'
                  "
                  :stroke-width="
                    (selectedNodeId === nodeId
                      ? 2.8
                      : (nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55
                        ? 2.2
                        : 1.6) * scale
                  "
                />
                <!-- 模式 A（默认）：动态缩放字号 + 智能换行将全名塞入圆内 -->
                <template v-if="labelPlacement === 'inside'">
                  <text
                    v-for="(line, lineIdx) in (nodeMetaMap.get(nodeId)?.fitted.lines ?? [''])"
                    :key="lineIdx"
                    x="0"
                    :y="
                      ((lineIdx - ((nodeMetaMap.get(nodeId)?.fitted.lines.length ?? 1) - 1) / 2) *
                        (nodeMetaMap.get(nodeId)?.fitted.lineHeight ?? 14)) *
                      scale
                    "
                    text-anchor="middle"
                    dominant-baseline="central"
                    :font-size="(nodeMetaMap.get(nodeId)?.fitted.fontSize ?? 12) * scale"
                    :font-weight="
                      selectedNodeId === nodeId || (nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55
                        ? 600
                        : 500
                    "
                    :fill="
                      selectedNodeId === nodeId
                        ? 'var(--color-accent-contrast)'
                        : 'var(--color-text-primary)'
                    "
                    style="pointer-events: none; user-select: none;"
                  >
                    {{ line }}
                  </text>
                </template>
                <!-- 模式 B（可选）：圆内显示首字，全名显示在圆下方 -->
                <text
                  v-else
                  text-anchor="middle"
                  dominant-baseline="central"
                  :font-size="Math.max(10, Math.round(config.radius * 0.72)) * scale"
                  :font-weight="(nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55 || selectedNodeId === nodeId ? 600 : 500"
                  :fill="
                    selectedNodeId === nodeId
                      ? 'var(--color-accent-contrast)'
                      : (nodeMetaMap.get(nodeId)?.ratio ?? 0) >= 0.55
                        ? 'var(--color-accent)'
                        : 'var(--color-text-secondary)'
                  "
                  style="pointer-events: none; user-select: none;"
                >
                  {{ nodeMetaMap.get(nodeId)?.initial ?? '' }}
                </text>
              </g>
            </template>
          </VNetworkGraph>

          <!-- 右下角画布缩放、复位与显示设置控制条 -->
          <div class="absolute bottom-3 right-3 z-20 flex flex-col items-end gap-2">
            <!-- 显示设置弹出面板 -->
            <div
              v-if="displaySettingsOpen"
              data-testid="graph-display-settings"
              class="w-60 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-3.5 text-xs shadow-xl"
            >
              <div class="mb-2.5 flex items-center justify-between">
                <span class="font-semibold text-[var(--color-text-primary)]">
                  {{ t('reader.graphDisplaySettings') }}
                </span>
                <button
                  type="button"
                  class="rounded p-0.5 text-[var(--color-text-tertiary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                  @click="displaySettingsOpen = false"
                >
                  <X aria-hidden="true" class="h-3.5 w-3.5" />
                </button>
              </div>

              <!-- 1. 人物姓名位置 -->
              <div class="space-y-1.5">
                <p class="text-[11px] font-medium text-[var(--color-text-secondary)]">
                  {{ t('reader.graphLabelPlacement') }}
                </p>
                <div class="grid grid-cols-2 gap-1 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5">
                  <button
                    type="button"
                    data-testid="graph-label-inside"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      labelPlacement === 'inside'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="labelPlacement = 'inside'"
                  >
                    {{ t('reader.graphLabelInside') }}
                  </button>
                  <button
                    type="button"
                    data-testid="graph-label-below"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      labelPlacement === 'below'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="labelPlacement = 'below'"
                  >
                    {{ t('reader.graphLabelBelow') }}
                  </button>
                </div>
              </div>

              <!-- 2. 节点大小 -->
              <div class="mt-3 space-y-1.5">
                <p class="text-[11px] font-medium text-[var(--color-text-secondary)]">
                  {{ t('reader.graphNodeSize') }}
                </p>
                <div class="grid grid-cols-3 gap-1 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5">
                  <button
                    type="button"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      nodeSize === 'compact'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="nodeSize = 'compact'"
                  >
                    {{ t('reader.graphSizeCompact') }}
                  </button>
                  <button
                    type="button"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      nodeSize === 'normal'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="nodeSize = 'normal'"
                  >
                    {{ t('reader.graphSizeNormal') }}
                  </button>
                  <button
                    type="button"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      nodeSize === 'large'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="nodeSize = 'large'"
                  >
                    {{ t('reader.graphSizeLarge') }}
                  </button>
                </div>
              </div>

              <!-- 3. 连线标签显示策略 -->
              <div class="mt-3 space-y-1.5">
                <p class="text-[11px] font-medium text-[var(--color-text-secondary)]">
                  {{ t('reader.graphEdgeLabels') }}
                </p>
                <div class="grid grid-cols-2 gap-1 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5">
                  <button
                    type="button"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      edgeLabelMode === 'always'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="edgeLabelMode = 'always'"
                  >
                    {{ t('reader.graphEdgeLabelsAlways') }}
                  </button>
                  <button
                    type="button"
                    :class="[
                      'rounded-md py-1 text-[11px] font-medium transition',
                      edgeLabelMode === 'focus'
                        ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                        : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                    ]"
                    @click="edgeLabelMode = 'focus'"
                  >
                    {{ t('reader.graphEdgeLabelsFocus') }}
                  </button>
                </div>
              </div>
            </div>

            <div
              data-testid="graph-canvas-controls"
              class="flex items-center gap-1 rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/92 p-1 shadow-md backdrop-blur-sm"
            >
              <button
                type="button"
                data-testid="graph-toggle-settings"
                :aria-label="t('reader.graphDisplaySettings')"
                :title="t('reader.graphDisplaySettings')"
                :class="[
                  'rounded-lg p-1.5 transition',
                  displaySettingsOpen
                    ? 'bg-[var(--color-accent)]/12 text-[var(--color-accent)]'
                    : 'text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]',
                ]"
                @click="displaySettingsOpen = !displaySettingsOpen"
              >
                <SlidersHorizontal aria-hidden="true" class="h-4 w-4" />
              </button>
              <span class="mx-0.5 h-4 w-px bg-[var(--color-border-subtle)]" />
              <button
                type="button"
                :aria-label="t('reader.graphZoomIn')"
                :title="t('reader.graphZoomIn')"
                class="rounded-lg p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                @click="handleZoomIn"
              >
                <ZoomIn aria-hidden="true" class="h-4 w-4" />
              </button>
              <button
                type="button"
                :aria-label="t('reader.graphZoomOut')"
                :title="t('reader.graphZoomOut')"
                class="rounded-lg p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                @click="handleZoomOut"
              >
                <ZoomOut aria-hidden="true" class="h-4 w-4" />
              </button>
              <span class="mx-0.5 h-4 w-px bg-[var(--color-border-subtle)]" />
              <button
                type="button"
                :aria-label="t('reader.graphFitView')"
                :title="t('reader.graphFitView')"
                class="rounded-lg p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                @click="handleFitView"
              >
                <Maximize aria-hidden="true" class="h-4 w-4" />
              </button>
              <button
                type="button"
                :aria-label="t('reader.graphResetLayout')"
                :title="t('reader.graphResetLayout')"
                class="rounded-lg p-1.5 text-[var(--color-text-secondary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                @click="handleResetLayout"
              >
                <RotateCcw aria-hidden="true" class="h-4 w-4" />
              </button>
            </div>
          </div>

          <!-- 轻量左下角 Hover 提示卡片（带防抖、不再全宽跳动） -->
          <Transition name="graph-toast">
            <div
              v-if="showHoverEdgeToast && hoveredEdge"
              data-testid="graph-hover-edge"
              class="pointer-events-none absolute bottom-3 left-3 z-10 max-w-sm rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-3.5 py-2.5 shadow-lg backdrop-blur-sm"
            >
              <div class="flex items-center justify-between gap-3">
                <div class="flex min-w-0 flex-wrap items-center gap-1.5 text-xs">
                  <span class="font-semibold text-[var(--color-text-primary)]">{{ nodeName(hoveredEdge.from) }}</span>
                  <span
                    class="rounded-full px-2 py-0.5 text-[11px] font-medium"
                    :style="{
                      color: hoveredEdge.relType === 'cooccur' ? 'var(--color-text-secondary)' : relTypeSolidColor(hoveredEdge.relType),
                      backgroundColor: relTypeSoftBg(hoveredEdge.relType),
                    }"
                  >
                    {{ edgeLabelText(hoveredEdge) }}
                  </span>
                  <span class="font-semibold text-[var(--color-text-primary)]">{{ nodeName(hoveredEdge.to) }}</span>
                </div>
                <span class="shrink-0 text-[11px] font-medium text-[var(--color-text-tertiary)]">
                  {{ Math.round(hoveredEdge.confidence * 100) }}%
                </span>
              </div>
              <p v-if="hoveredEdge.evidence" class="mt-1.5 line-clamp-2 text-xs leading-relaxed text-[var(--color-text-secondary)]">
                “{{ hoveredEdge.evidence }}”
              </p>
              <p class="mt-1 text-[11px] text-[var(--color-text-tertiary)]">
                {{ t('reader.graphFirstChapter', { n: formatProgressPct(hoveredEdge.firstProgress) }) }}
              </p>
            </div>

            <div
              v-else-if="showHoverNodeToast && hoveredNode"
              data-testid="graph-hover-node"
              class="pointer-events-none absolute bottom-3 left-3 z-10 max-w-xs rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-3.5 py-2.5 shadow-lg backdrop-blur-sm"
            >
              <div class="flex items-center justify-between gap-3">
                <span class="text-sm font-semibold text-[var(--color-text-primary)]">{{ hoveredNode.canonical }}</span>
                <span class="shrink-0 rounded-full bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[11px] text-[var(--color-text-secondary)]">
                  {{ t('reader.graphChapterCount', { n: hoveredNode.chapterCount }) }}
                </span>
              </div>
              <p class="mt-1 text-xs text-[var(--color-text-tertiary)]">
                {{ t('reader.graphConnections', { n: hoveredNodeRelCount }) }} · {{ t('reader.graphClickToInspect') }}
              </p>
            </div>
          </Transition>
        </div>

        <!-- 详情检查器：大画布采用右侧停靠分栏（不遮挡画布）；窄抽屉采用底部全宽卡片 -->
        <aside
          v-if="hasInspectorOpen"
          data-testid="graph-node-detail"
          :class="
            isLargeCanvas
              ? 'flex w-[360px] shrink-0 flex-col border-l border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]'
              : 'absolute inset-x-2 bottom-2 z-20 flex max-h-[60%] flex-col overflow-hidden rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] shadow-2xl'
          "
        >
          <!-- 情况 A：选中人物 -->
          <template v-if="selectedNode">
            <!-- 吸顶人物信息 Header -->
            <div class="shrink-0 border-b border-[var(--color-border-subtle)] px-4 py-3.5">
              <div class="flex items-start justify-between gap-2.5">
                <div class="flex min-w-0 items-center gap-3">
                  <div
                    class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-base font-semibold text-[var(--color-accent-contrast)] shadow-sm"
                  >
                    {{ getNodeInitial(selectedNode.canonical) }}
                  </div>
                  <div class="min-w-0">
                    <h3
                      :class="[
                        'truncate font-semibold text-[var(--color-text-primary)]',
                        isLargeCanvas ? 'text-base' : 'text-sm',
                      ]"
                    >
                      {{ selectedNode.canonical }}
                    </h3>
                    <div class="mt-0.5 flex flex-wrap items-center gap-2 text-xs text-[var(--color-text-tertiary)]">
                      <span>{{ t('reader.graphChapterCount', { n: selectedNode.chapterCount }) }}</span>
                      <span>·</span>
                      <span>{{ t('reader.graphConnections', { n: selectedAllRels.length }) }}</span>
                    </div>
                  </div>
                </div>
                <button
                  type="button"
                  :aria-label="t('reader.graphClose')"
                  :title="t('reader.graphClose')"
                  class="rounded-lg p-1.5 text-[var(--color-text-tertiary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                  @click="clearSelection"
                >
                  <X aria-hidden="true" class="h-4 w-4" />
                </button>
              </div>

              <!-- 别名胶囊 -->
              <div v-if="selectedAliases.length > 0" class="mt-2.5 flex flex-wrap items-center gap-1.5">
                <span class="text-[11px] font-medium text-[var(--color-text-tertiary)]">
                  {{ t('reader.graphAliases') }}:
                </span>
                <span
                  v-for="alias in selectedAliases"
                  :key="alias"
                  class="rounded-md bg-[var(--color-surface-sunken)] px-2 py-0.5 text-[11px] text-[var(--color-text-secondary)]"
                >
                  {{ alias }}
                </span>
              </div>

              <!-- 检查器内部关系过滤 -->
              <div
                v-if="selectedSemanticCount > 0 && selectedCooccurCount > 0"
                class="mt-3 inline-flex rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] p-0.5 text-[11px]"
              >
                <button
                  type="button"
                  :class="[
                    'rounded-md px-2.5 py-1 font-medium transition',
                    detailRelFilter === 'all'
                      ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                      : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                  ]"
                  @click="detailRelFilter = 'all'"
                >
                  {{ t('reader.graphFilterAll') }} ({{ selectedAllRels.length }})
                </button>
                <button
                  type="button"
                  :class="[
                    'rounded-md px-2.5 py-1 font-medium transition',
                    detailRelFilter === 'semantic'
                      ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                      : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                  ]"
                  @click="detailRelFilter = 'semantic'"
                >
                  {{ t('reader.graphFilterSemantic') }} ({{ selectedSemanticCount }})
                </button>
                <button
                  type="button"
                  :class="[
                    'rounded-md px-2.5 py-1 font-medium transition',
                    detailRelFilter === 'cooccur'
                      ? 'bg-[var(--color-surface-raised)] text-[var(--color-text-primary)] shadow-sm'
                      : 'text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]',
                  ]"
                  @click="detailRelFilter = 'cooccur'"
                >
                  {{ t('reader.graphCooccur') }} ({{ selectedCooccurCount }})
                </button>
              </div>
            </div>

            <!-- 关系卡片滚动列表 -->
            <div class="min-h-0 flex-1 overflow-y-auto px-4 py-3">
              <ul v-if="selectedRels.length > 0" class="space-y-2.5">
                <li
                  v-for="rel in selectedRels"
                  :key="rel.id"
                  class="rounded-xl border border-[var(--color-border-subtle)]/80 bg-[var(--color-surface)] p-3 transition hover:border-[var(--color-accent)]/50"
                >
                  <div class="flex items-center justify-between gap-2">
                    <button
                      type="button"
                      class="flex min-w-0 items-center gap-1.5 text-left text-[13px] font-semibold text-[var(--color-text-primary)] transition hover:text-[var(--color-accent)]"
                      @click="selectNodeById(peerId(rel, selectedNode.id))"
                    >
                      <span
                        v-if="relationDirectionArrow(rel, selectedNode.id)"
                        class="text-xs font-normal text-[var(--color-text-tertiary)]"
                      >
                        {{ relationDirectionArrow(rel, selectedNode.id) }}
                      </span>
                      <span class="truncate">{{ peerName(rel, selectedNode.id) }}</span>
                    </button>
                    <span
                      class="shrink-0 rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                      :style="{
                        color: rel.relType === 'cooccur' ? 'var(--color-text-secondary)' : relTypeSolidColor(rel.relType),
                        backgroundColor: relTypeSoftBg(rel.relType),
                      }"
                    >
                      {{ edgeLabelText(rel) }}
                    </span>
                  </div>

                  <blockquote
                    v-if="rel.evidence"
                    class="mt-2 border-l-2 border-[var(--color-border-subtle)] pl-2.5 text-xs leading-relaxed text-[var(--color-text-secondary)]"
                  >
                    “{{ rel.evidence }}”
                  </blockquote>

                  <div class="mt-2 flex items-center justify-between text-[11px] text-[var(--color-text-tertiary)]">
                    <span>{{ t('reader.graphConfidence', { n: Math.round(rel.confidence * 100) }) }}</span>
                    <span>{{ t('reader.graphFirstChapter', { n: formatProgressPct(rel.firstProgress) }) }}</span>
                  </div>
                </li>
              </ul>
              <p v-else class="py-8 text-center text-xs text-[var(--color-text-tertiary)]">
                {{ t('reader.graphNoFilteredRels') }}
              </p>
            </div>
          </template>

          <!-- 情况 B：选中关系边 -->
          <template v-else-if="selectedEdge">
            <div class="flex shrink-0 items-center justify-between border-b border-[var(--color-border-subtle)] px-4 py-3.5">
              <h3 class="text-sm font-semibold text-[var(--color-text-primary)]">
                {{ t('reader.graphEdgeDetail') }}
              </h3>
              <button
                type="button"
                :aria-label="t('reader.graphClose')"
                :title="t('reader.graphClose')"
                class="rounded-lg p-1.5 text-[var(--color-text-tertiary)] transition hover:bg-[var(--color-surface-sunken)] hover:text-[var(--color-text-primary)]"
                @click="clearSelection"
              >
                <X aria-hidden="true" class="h-4 w-4" />
              </button>
            </div>
            <div class="min-h-0 flex-1 overflow-y-auto px-4 py-4">
              <div class="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-3 py-1.5 text-sm font-semibold text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)]"
                  @click="selectNodeById(selectedEdge.from)"
                >
                  {{ nodeName(selectedEdge.from) }}
                </button>
                <span
                  class="rounded-full px-3 py-1 text-xs font-semibold"
                  :style="{
                    color: selectedEdge.relType === 'cooccur' ? 'var(--color-text-secondary)' : relTypeSolidColor(selectedEdge.relType),
                    backgroundColor: relTypeSoftBg(selectedEdge.relType),
                  }"
                >
                  {{ edgeLabelText(selectedEdge) }}
                </span>
                <button
                  type="button"
                  class="rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface)] px-3 py-1.5 text-sm font-semibold text-[var(--color-text-primary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-accent)]"
                  @click="selectNodeById(selectedEdge.to)"
                >
                  {{ nodeName(selectedEdge.to) }}
                </button>
              </div>

              <div class="mt-4 flex items-center justify-between rounded-lg bg-[var(--color-surface-sunken)] px-3 py-2 text-xs text-[var(--color-text-secondary)]">
                <span>{{ t('reader.graphConfidence', { n: Math.round(selectedEdge.confidence * 100) }) }}</span>
                <span>{{ t('reader.graphFirstChapter', { n: formatProgressPct(selectedEdge.firstProgress) }) }}</span>
              </div>

              <blockquote
                v-if="selectedEdge.evidence"
                class="mt-4 rounded-r-lg border-l-2 border-[var(--color-accent)] bg-[var(--color-surface)] py-2.5 pl-3.5 pr-3 text-xs leading-relaxed text-[var(--color-text-primary)]"
              >
                “{{ selectedEdge.evidence }}”
              </blockquote>
            </div>
          </template>
        </aside>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.graph-canvas-bg {
  background-color: var(--color-surface);
  background-image: radial-gradient(var(--color-border-subtle) 1px, transparent 1px);
  background-size: 22px 22px;
}

.graph-node-group {
  transition: opacity 160ms ease;
}

.graph-toast-enter-active,
.graph-toast-leave-active {
  transition: opacity 150ms ease, transform 150ms ease;
}

.graph-toast-enter-from,
.graph-toast-leave-to {
  opacity: 0;
  transform: translateY(4px);
}
</style>
