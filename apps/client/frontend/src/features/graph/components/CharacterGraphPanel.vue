<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ExternalLink, Maximize2, Minimize2 } from 'lucide-vue-next'
import { usePlatform } from '../../../platform'
import {
  VNetworkGraph,
  type Edges,
  type EventHandlers,
  type Nodes,
  type UserConfigs,
} from 'v-network-graph'
import { ForceLayout, type ForceEdgeDatum, type ForceNodeDatum } from 'v-network-graph/lib/force-layout'
import type * as d3ForceType from 'd3-force'
import * as d3Force from 'd3-force'
import 'v-network-graph/lib/style.css'
import { useCharacterGraph } from '../graphStore'
import type { CharacterGraphEdge, CharacterGraphNode } from '../types'
import type { CharacterGraphRelType } from '../../../api/contract'

/**
 * 人物关系图谱面板（M6-3）。
 *
 * 设计要点：
 *
 * 1. **随进度揭示（防剧透）**：只渲染「当前已读章节」的子图 ——
 *    graphStore.filterGraphByChapter 是闸门，本组件不再做章节判断。
 *    顶部常驻「当前进度：第 N 章」，让读者知道图谱为什么"不全"。
 *
 * 2. **空态是正常情况**：后端抽取流水线（M6-1/2）还在并行开发，
 *    很多书会返回空图谱。空态显示引导文案，不报错、不转圈。
 *
 * 3. **共现边用虚线**：relType === 'cooccur' 的边只是"同章出现"，
 *    与有明确语义的关系（父女/恋人）视觉权重必须不同。
 *
 * 4. 节点 = 人物卡片（canonical 名 + 出场章数），点击出侧栏详情；
 *    拖动 / 缩放是 v-network-graph 内建行为（view.panEnabled / zoomEnabled）。
 */

const props = defineProps<{
  bookId: string
  /** 当前阅读章节序号（useFoliateEngine 的 lastLocation.index）。 */
  currentChapterIndex: number
  /** 独立窗口模式：默认占满视口且隐藏嵌套放大/新窗口按钮。 */
  standalone?: boolean
}>()

const { t } = useI18n()
const platform = usePlatform()

const showAllChapters = ref(props.currentChapterIndex >= 9999)
const coreOnly = ref(true)
const expanded = ref(false)
const relTypeFilter = ref<'all' | 'semantic' | CharacterGraphRelType>('all')

const REL_TYPE_COLORS: Record<CharacterGraphRelType, string> = {
  kinship: '#d97706',
  romantic: '#ec4899',
  ally: '#10b981',
  rival: '#ef4444',
  superior: '#8b5cf6',
  other: '#64748b',
  cooccur: 'rgba(148, 163, 184, 0.35)',
}

const DIRECTED_REL_TYPES = new Set<CharacterGraphRelType>(['superior', 'kinship'])

function relTypeColor(relType: CharacterGraphRelType): string {
  return REL_TYPE_COLORS[relType] ?? REL_TYPE_COLORS.other
}

function relTypeLabel(relType: CharacterGraphRelType): string {
  return t(`reader.graphRelType.${relType}`)
}

const hasSemanticEdges = computed(() => graph.edges.value.some((e) => e.relType !== 'cooccur'))

const availableRelTypes = computed<CharacterGraphRelType[]>(() => {
  const present = new Set<CharacterGraphRelType>()
  for (const e of graph.edges.value) {
    present.add(e.relType)
  }
  const order: CharacterGraphRelType[] = ['kinship', 'romantic', 'ally', 'rival', 'superior', 'other', 'cooccur']
  return order.filter((rt) => present.has(rt))
})

async function openStandaloneWindow(): Promise<void> {
  if (!props.bookId) return
  if (platform.window.openGraphWindow) {
    await platform.window.openGraphWindow(props.bookId, effectiveMaxChapter.value)
    return
  }
  expanded.value = true
}

const isLargeCanvas = computed(() => Boolean(props.standalone) || expanded.value)
function handleKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape' && expanded.value) {
    expanded.value = false
  }
}
onMounted(() => window.addEventListener('keydown', handleKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', handleKeydown))

const effectiveMaxChapter = computed(() =>
  showAllChapters.value ? 9999 : props.currentChapterIndex,
)

const graph = useCharacterGraph(
  () => props.bookId,
  () => effectiveMaxChapter.value,
)

// 首次挂载、切换书或阅读章节推进时重新拉取。
watch(
  () => [props.bookId, effectiveMaxChapter.value] as const,
  (curr, prev) => {
    const id = curr[0]
    const prevId = prev?.[0]
    const chChanged = curr[1] !== prev?.[1]
    if (id !== '' && (id !== prevId || chChanged || !graph.loaded.value)) void graph.reload()
  },
  { immediate: true },
)

/**
 * 展示层智能降噪（默认 coreOnly = true）：
 * 书里常有 50+ 龙套与上千条同章共现边，全量画在图上会糊成灰色毛线球。
 * 核心模式默认保留 Top 24 主要人物 + 非 cooccur 语义边 + 每人 Top 3 强共现边，
 * 既看清主线关系网，也可随时切回「全部节点」。
 */
const displayNodes = computed<CharacterGraphNode[]>(() => {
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

const displayEdges = computed<CharacterGraphEdge[]>(() => {
  const nodeIds = new Set(displayNodes.value.map((n) => n.id))
  const inScope = graph.edges.value.filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to))

  // 若同一对节点之间已存在真实语义边，则抑制重复的 cooccur 虚线，避免画面杂乱。
  const semanticPairs = new Set<string>()
  for (const e of inScope) {
    if (e.relType !== 'cooccur') {
      const pairKey = e.from < e.to ? `${e.from}|${e.to}` : `${e.to}|${e.from}`
      semanticPairs.add(pairKey)
    }
  }
  const deduped = inScope.filter((e) => {
    if (e.relType !== 'cooccur') return true
    const pairKey = e.from < e.to ? `${e.from}|${e.to}` : `${e.to}|${e.from}`
    return !semanticPairs.has(pairKey)
  })

  const filteredByType = deduped.filter((e) => {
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
  // 共现边按置信度降序，每个节点最多保留前 3 条强共现边，总上限 55 条。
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

const maxChapterCount = computed(() => {
  let max = 1
  for (const n of displayNodes.value) {
    if (n.chapterCount > max) max = n.chapterCount
  }
  return max
})

function calcNodeRadius(chapterCount: number, maxCount: number): number {
  const ratio = maxCount > 0 ? Math.min(1, Math.max(0, chapterCount / maxCount)) : 0
  return Math.round(14 + ratio * 14)
}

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
  for (const e of displayEdges.value) {
    out[e.id] = {
      id: e.id,
      source: e.from,
      target: e.to,
      label: e.relType !== 'cooccur' ? (e.relLabel || relTypeLabel(e.relType)) : undefined,
      dashed: e.relType === 'cooccur',
      directed: DIRECTED_REL_TYPES.has(e.relType),
      relType: e.relType,
      color: relTypeColor(e.relType),
      confidence: e.confidence,
    }
  }
  return out
})

/** 力导向布局：d3-force 模拟，拖动固定位置。 */
const layoutHandler = new ForceLayout({
  positionFixedByDrag: true,
  positionFixedByClickWithAltKey: true,
  createSimulation: (
    d3: typeof d3ForceType,
    nodes: ForceNodeDatum[],
    edges: ForceEdgeDatum[],
  ) =>
    d3
      .forceSimulation(nodes)
      .force('charge', d3Force.forceManyBody().strength(isLargeCanvas.value ? -650 : -360))
      .force(
        'link',
        d3Force
          .forceLink<ForceNodeDatum, ForceEdgeDatum>(edges)
          .id((d) => d.id)
          .distance(isLargeCanvas.value ? 185 : 135),
      )
      .force('center', d3Force.forceCenter())
      .force('collide', d3Force.forceCollide(isLargeCanvas.value ? 52 : 38)),
})

const hoveredNodeId = ref<string | null>(null)
const hoveredEdgeId = ref<string | null>(null)

function isIncidentToHovered(edge: { source: string; target: string; id?: string }): boolean {
  if (hoveredEdgeId.value !== null && edge.id === hoveredEdgeId.value) return true
  if (hoveredNodeId.value !== null) {
    return edge.source === hoveredNodeId.value || edge.target === hoveredNodeId.value
  }
  return false
}

const configs = reactive<UserConfigs>({
  view: {
    panEnabled: true,
    zoomEnabled: true,
    fitContentMargin: 24,
    autoPanAndZoomOnLoad: 'fit-content',
    layoutHandler,
  },
  node: {
    normal: {
      type: 'circle',
      radius: (node) => (node as { radius?: number }).radius ?? 18,
      color: 'var(--color-surface-sunken)',
      strokeColor: 'var(--color-accent)',
      strokeWidth: 1.5,
    },
    hover: { color: 'var(--color-surface-raised)', strokeWidth: 2.5 },
    selected: { strokeWidth: 3 },
    selectable: true,
    label: {
      visible: true,
      fontSize: 11,
      color: 'var(--color-text-primary)',
      direction: 'south',
      margin: 4,
    },
  },
  edge: {
    normal: {
      width: (edge) => {
        const e = edge as { source: string; target: string; id?: string; confidence?: number }
        if (isIncidentToHovered(e)) return 2.5
        return 0.8 + (e.confidence ?? 0.3) * 1.2
      },
      color: (edge) => {
        const e = edge as { source: string; target: string; id?: string; dashed?: boolean; color?: string }
        if (isIncidentToHovered(e)) return 'var(--color-accent)'
        return e.color ?? (e.dashed ? 'rgba(148, 163, 184, 0.35)' : 'var(--color-border-subtle)')
      },
      // ★ 共现边 = 稀疏虚线（不抢主视觉）。
      dasharray: (edge) => ((edge as { dashed?: boolean }).dashed ? '3 4' : '0'),
    },
    hover: { color: 'var(--color-accent)', width: 2.5 },
    selectable: true,
    label: {
      fontSize: 10,
      color: 'var(--color-text-secondary)',
      margin: 2,
      padding: 2,
      background: {
        visible: true,
        color: 'var(--color-surface)',
        padding: { vertical: 1, horizontal: 4 },
        borderRadius: 4,
      },
    },
    marker: {
      target: {
        type: ([edge]) => ((edge as { directed?: boolean }).directed ? 'arrow' : 'none'),
        width: 4,
        height: 4,
      },
    },
  },
})

/** 选中节点的侧栏详情。 */
const selectedNodeId = ref<string | null>(null)
const selectedNode = computed<CharacterGraphNode | null>(() => {
  if (selectedNodeId.value === null) return null
  return graph.nodes.value.find((n) => n.id === selectedNodeId.value) ?? null
})
/** 选中节点的关系列表（侧栏，按置信度降序）。 */
const selectedRels = computed<CharacterGraphEdge[]>(() => {
  if (selectedNodeId.value === null) return []
  return graph.edges.value
    .filter((e) => e.from === selectedNodeId.value || e.to === selectedNodeId.value)
    .slice()
    .sort((a, b) => b.confidence - a.confidence)
})

const hoveredNode = computed<CharacterGraphNode | null>(() => {
  if (hoveredNodeId.value === null) return null
  return graph.nodes.value.find((n) => n.id === hoveredNodeId.value) ?? null
})

const hoveredAliases = computed<string[]>(() => hoveredNode.value?.aliases ?? [])
const selectedAliases = computed<string[]>(() => selectedNode.value?.aliases ?? [])

const hoveredNodeRels = computed<CharacterGraphEdge[]>(() => {
  if (hoveredNodeId.value === null) return []
  return graph.edges.value
    .filter((e) => e.from === hoveredNodeId.value || e.to === hoveredNodeId.value)
    .slice()
    .sort((a, b) => b.confidence - a.confidence)
})

const hoveredEdge = computed<CharacterGraphEdge | null>(() => {
  if (hoveredEdgeId.value === null) return null
  return graph.edges.value.find((e) => e.id === hoveredEdgeId.value) ?? null
})

function edgeLabelText(e: CharacterGraphEdge): string {
  if (e.relLabel) return e.relLabel
  return relTypeLabel(e.relType)
}

function relationConnector(e: CharacterGraphEdge, selfId: string): string {
  if (!DIRECTED_REL_TYPES.has(e.relType)) return peerName(e, selfId)
  return e.from === selfId ? `→ ${nodeName(e.to)}` : `← ${nodeName(e.from)}`
}

function peerName(e: CharacterGraphEdge, selfId: string): string {
  return nodeName(e.from === selfId ? e.to : e.from)
}

function nodeName(id: string): string {
  return graph.nodes.value.find((n) => n.id === id)?.canonical ?? id
}

const eventHandlers: EventHandlers = {
  'node:click': ({ node }) => {
    selectedNodeId.value = node
  },
  'view:click': () => {
    selectedNodeId.value = null
  },
  'node:pointerover': ({ node }) => {
    hoveredNodeId.value = node
    hoveredEdgeId.value = null
  },
  'node:pointerout': ({ node }) => {
    if (hoveredNodeId.value === node) hoveredNodeId.value = null
  },
  'edge:pointerover': ({ edge }) => {
    if (edge) {
      hoveredEdgeId.value = edge
      hoveredNodeId.value = null
    }
  },
  'edge:pointerout': ({ edge }) => {
    if (hoveredEdgeId.value === edge) hoveredEdgeId.value = null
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
          ? 'flex h-full w-full flex-col bg-[var(--color-surface)] p-4'
          : expanded
            ? 'fixed inset-4 z-50 flex flex-col rounded-xl border border-[var(--color-border-subtle)] bg-[var(--color-surface)] p-4 shadow-2xl'
            : 'flex h-full flex-col bg-[var(--color-surface)]'
      "
    >
      <!-- 顶部：当前进度 + 精简/全书/放大控制 -->
      <div class="mb-2 flex shrink-0 flex-wrap items-center justify-between gap-1.5 text-[11px] text-[var(--color-text-tertiary)]">
        <div class="flex min-w-0 items-center gap-2">
          <span data-testid="graph-progress" class="truncate">
            {{
              showAllChapters
                ? t('reader.graphShowAll')
                : t('reader.graphProgress', { n: graph.maxChapter.value + 1 })
            }}
          </span>
          <span v-if="displayNodes.length > 0" class="shrink-0 text-[10px] opacity-80">
            {{ t('reader.graphSummary', { nodes: displayNodes.length, edges: displayEdges.length }) }}
          </span>
        </div>
        <div class="flex shrink-0 items-center gap-1">
          <button
            v-if="graph.nodes.value.length > 16"
            type="button"
            data-testid="graph-toggle-core"
            class="rounded border border-[var(--color-border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
            @click="coreOnly = !coreOnly"
          >
            {{ coreOnly ? t('reader.graphAllNodes') : t('reader.graphCoreOnly') }}
          </button>
          <button
            v-if="props.bookId !== ''"
            type="button"
            data-testid="graph-toggle-all"
            class="rounded border border-[var(--color-border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
            @click="showAllChapters = !showAllChapters"
          >
            {{ showAllChapters ? t('reader.graphSpoilerFree') : t('reader.graphShowAll') }}
          </button>
          <span v-if="graph.generating.value">
            {{ t('reader.graphGenerating', { n: graph.generateProgress.value }) }}
          </span>
          <span v-else-if="graph.loading.value">{{ t('ai.loading') }}</span>
          <button
            v-else-if="graph.nodes.value.length > 0"
            type="button"
            data-testid="graph-regenerate"
            class="rounded border border-[var(--color-border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
            @click="graph.generate()"
          >
            {{ t('reader.graphRegenerate') }}
          </button>
          <button
            v-if="!props.standalone && props.bookId !== ''"
            type="button"
            data-testid="graph-open-window"
            :aria-label="t('reader.graphOpenWindow')"
            :title="t('reader.graphOpenWindow')"
            class="rounded border border-[var(--color-border-subtle)] p-1 text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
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
            class="rounded border border-[var(--color-border-subtle)] p-1 text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
            @click="expanded = !expanded"
          >
            <Minimize2 v-if="expanded" aria-hidden="true" class="h-3.5 w-3.5" />
            <Maximize2 v-else aria-hidden="true" class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      <!-- 关系类型筛选与图例（仅在存在语义关系时显示） -->
      <div
        v-if="hasSemanticEdges && !isEmpty"
        data-testid="graph-reltype-filters"
        class="mb-2 flex shrink-0 flex-wrap items-center gap-1 text-[10px]"
      >
        <button
          type="button"
          :class="[
            'rounded-full border px-2 py-0.5 transition',
            relTypeFilter === 'all'
              ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/10 text-[var(--color-accent)] font-medium'
              : 'border-[var(--color-border-subtle)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
          ]"
          @click="relTypeFilter = 'all'"
        >
          {{ t('reader.graphFilterAll') }}
        </button>
        <button
          type="button"
          :class="[
            'rounded-full border px-2 py-0.5 transition',
            relTypeFilter === 'semantic'
              ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/10 text-[var(--color-accent)] font-medium'
              : 'border-[var(--color-border-subtle)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
          ]"
          @click="relTypeFilter = 'semantic'"
        >
          {{ t('reader.graphFilterSemantic') }}
        </button>
        <button
          v-for="rt in availableRelTypes"
          :key="rt"
          type="button"
          :class="[
            'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 transition',
            relTypeFilter === rt
              ? 'border-[var(--color-accent)] bg-[var(--color-accent)]/10 text-[var(--color-accent)] font-medium'
              : 'border-[var(--color-border-subtle)] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]',
          ]"
          @click="relTypeFilter = rt"
        >
          <span
            class="inline-block h-1.5 w-1.5 rounded-full"
            :style="{ backgroundColor: relTypeColor(rt) }"
          />
          {{ relTypeLabel(rt) }}
        </button>
      </div>

    <p
      v-if="props.bookId === '' || graph.notFound.value"
      data-testid="graph-not-found"
      class="mb-2 shrink-0 rounded border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-2.5 py-2 text-[11px] leading-relaxed text-[var(--color-text-secondary)]"
    >
      {{ t('reader.graphNotAvailable') }}
    </p>

    <p
      v-else-if="graph.error.value"
      data-testid="graph-error"
      class="mb-2 shrink-0 rounded border border-danger/20 bg-danger/10 px-2 py-1.5 text-[10px] text-danger-fg"
    >
      {{ graph.error.value }}
    </p>

    <!-- 空态：区分「封面/序言暂无人名但全书已有图谱」与「尚未生成图谱」 -->
    <div
      v-if="isEmpty"
      data-testid="graph-empty"
      class="flex flex-1 flex-col items-center justify-center gap-3 px-4 py-8 text-center text-xs leading-relaxed text-[var(--color-text-tertiary)]"
    >
      <template v-if="graph.hasFullGraph.value && !showAllChapters">
        <p>{{ t('reader.graphEmptyChapterWithFull', { n: graph.maxChapter.value + 1 }) }}</p>
        <div class="flex flex-wrap items-center justify-center gap-2">
          <button
            type="button"
            data-testid="graph-view-full-book"
            class="rounded-md bg-[var(--color-accent)] px-3 py-1.5 text-xs font-medium text-white shadow-sm transition hover:opacity-90"
            @click="showAllChapters = true"
          >
            {{ t('reader.graphViewFullBook') }}
          </button>
          <button
            type="button"
            data-testid="graph-regenerate-empty"
            :disabled="graph.generating.value"
            class="rounded-md border border-[var(--color-border-subtle)] px-3 py-1.5 text-xs text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)] disabled:opacity-50"
            @click="graph.generate()"
          >
            {{ t('reader.graphRegenerate') }}
          </button>
        </div>
      </template>
      <template v-else>
        <p>{{ t('reader.graphEmpty') }}</p>
        <button
          type="button"
          data-testid="graph-generate"
          :disabled="graph.generating.value"
          class="rounded-md bg-[var(--color-accent)] px-3 py-1.5 text-xs font-medium text-white shadow-sm transition hover:opacity-90 disabled:opacity-50"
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

    <div v-else class="relative min-h-0 flex-1">
      <VNetworkGraph
        class="h-full w-full"
        :nodes="vngNodes"
        :edges="vngEdges"
        :configs="configs"
        :event-handlers="eventHandlers"
      />

      <!-- 悬停浮窗：鼠标放上节点或连线时即时预览关系 -->
      <div
        v-if="hoveredEdge"
        data-testid="graph-hover-edge"
        class="pointer-events-none absolute bottom-2 left-2 right-2 z-10 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-2.5 py-2 text-[11px] shadow-lg backdrop-blur-sm"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium text-[var(--color-text-primary)]">
            {{ nodeName(hoveredEdge.from) }}
            <span
              class="mx-1 font-semibold"
              :style="{ color: hoveredEdge.relType === 'cooccur' ? 'var(--color-accent)' : relTypeColor(hoveredEdge.relType) }"
            >
              {{ edgeLabelText(hoveredEdge) }}
            </span>
            {{ nodeName(hoveredEdge.to) }}
          </span>
          <span class="shrink-0 text-[10px] text-[var(--color-text-tertiary)]">
            {{ t('reader.graphConfidence', { n: Math.round(hoveredEdge.confidence * 100) }) }}
          </span>
        </div>
        <p class="mt-0.5 text-[10px] text-[var(--color-text-tertiary)]">
          {{ t('reader.graphFirstChapter', { n: hoveredEdge.firstChapter + 1 }) }}
        </p>
        <p v-if="hoveredEdge.evidence" class="mt-1 line-clamp-2 text-[10px] italic text-[var(--color-text-secondary)]">
          “{{ hoveredEdge.evidence }}”
        </p>
      </div>

      <div
        v-else-if="hoveredNode"
        data-testid="graph-hover-node"
        class="pointer-events-none absolute bottom-2 left-2 right-2 z-10 rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)]/95 px-2.5 py-2 text-[11px] shadow-lg backdrop-blur-sm"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="font-semibold text-[var(--color-text-primary)]">{{ hoveredNode.canonical }}</span>
          <span class="shrink-0 text-[10px] text-[var(--color-text-tertiary)]">
            {{ t('reader.graphChapterCount', { n: hoveredNode.chapterCount }) }}
          </span>
        </div>
        <p v-if="hoveredAliases.length > 0" class="mt-0.5 truncate text-[10px] text-[var(--color-text-tertiary)]">
          {{ t('reader.graphAliases') }}: {{ hoveredAliases.slice(0, 4).join('、') }}
          <span v-if="hoveredAliases.length > 4">+{{ hoveredAliases.length - 4 }}</span>
        </p>
        <ul v-if="hoveredNodeRels.length > 0" class="mt-1.5 space-y-0.5 border-t border-[var(--color-border-subtle)] pt-1">
          <li
            v-for="rel in hoveredNodeRels.slice(0, 4)"
            :key="rel.id"
            class="flex items-center justify-between text-[10px] text-[var(--color-text-secondary)]"
          >
            <span class="truncate">
              {{ peerName(rel, hoveredNode.id) }}
              <span class="mx-1 text-[var(--color-accent)]">· {{ edgeLabelText(rel) }}</span>
            </span>
            <span class="ml-2 shrink-0 text-[var(--color-text-tertiary)]">{{ Math.round(rel.confidence * 100) }}%</span>
          </li>
        </ul>
      </div>

      <!-- 节点详情侧栏 -->
      <div
        v-if="selectedNode"
        data-testid="graph-node-detail"
        class="absolute right-1 top-1 z-20 max-h-[70%] w-48 overflow-y-auto rounded-lg border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] p-2.5 text-xs shadow-xl"
      >
        <p class="text-sm font-semibold text-[var(--color-text-primary)]">
          {{ selectedNode.canonical }}
        </p>
        <p class="mt-0.5 text-[10px] text-[var(--color-text-tertiary)]">
          {{ t('reader.graphChapterCount', { n: selectedNode.chapterCount }) }}
        </p>
        <p v-if="selectedAliases.length > 0" class="mt-1 text-[10px] leading-snug text-[var(--color-text-tertiary)]">
          {{ t('reader.graphAliases') }}: {{ selectedAliases.join('、') }}
        </p>
        <div v-if="selectedRels.length > 0" class="mt-2 border-t border-[var(--color-border-subtle)] pt-1.5">
          <p class="mb-1 text-[10px] font-medium text-[var(--color-text-tertiary)]">
            {{ t('reader.graphConnections', { n: selectedRels.length }) }}
          </p>
          <ul class="space-y-1">
            <li
              v-for="rel in selectedRels"
              :key="rel.id"
              class="text-[10px] text-[var(--color-text-secondary)]"
            >
              <div class="flex items-center justify-between gap-1">
                <span class="truncate font-medium">{{ relationConnector(rel, selectedNode.id) }}</span>
                <span
                  class="shrink-0 font-medium"
                  :style="{ color: rel.relType === 'cooccur' ? 'var(--color-accent)' : relTypeColor(rel.relType) }"
                >
                  {{ edgeLabelText(rel) }}
                </span>
              </div>
              <div class="text-[9px] text-[var(--color-text-tertiary)]">
                {{ Math.round(rel.confidence * 100) }}%
                <span v-if="rel.evidence">· “{{ rel.evidence }}”</span>
              </div>
            </li>
          </ul>
        </div>
        <button
          type="button"
          class="mt-2 w-full rounded border border-[var(--color-border-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--color-text-secondary)] hover:bg-[var(--color-surface-sunken)]"
          @click="selectedNodeId = null"
        >
          {{ t('reader.graphClose') }}
        </button>
      </div>
    </div>
    </div>
  </Teleport>
</template>
