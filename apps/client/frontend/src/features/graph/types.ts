/**
 * 人物关系图谱的契约类型（M6）。
 *
 * 类型权威来源是 api/openapi.yaml → scripts/gen-api-types.mjs → src/api/schema.d.ts，
 * 经 src/api/contract.ts 导出。本文件只做 re-export，让 features/graph 内的
 * 引用路径稳定（`./types`），不直接散落引用 contract。
 *
 * 三条语义（与 contract.ts 注释一致，复制到这里是因为类型本身表达不了）：
 *
 * 1. **防剧透是硬语义**：请求必须传 `maxChapter` = 读者当前读到的章节序号，
 *    服务端只返回 `firstChapter <= maxChapter` 的节点与边。客户端不得传全书总章数。
 * 2. **空图谱是合法状态**（nodes: []），不是 404：表示该书还没跑过 entity_normalize。
 * 3. **边置信度分级**：≥0.85 实线，0.5–0.85 虚线推测，<0.5 仅共现。
 */

import type {
  CharacterGraph,
  CharacterGraphEdge,
  CharacterGraphNode,
} from '../../api/contract'

export type { CharacterGraphEdge, CharacterGraphNode }

/** GET /v1/books/{bookId}/character-graph 的响应体（= CharacterGraph）。 */
export type CharacterGraphResponse = CharacterGraph

/**
 * 过滤函数操作的「图谱视图」：只有 nodes/edges，不带 bookId/maxChapter 回显字段。
 *
 * 为什么单独拆出来：filterGraphByChapter 是纯函数，输入可以是「完整响应」也可以是
 * 「已过滤的中间结果」，它只关心 nodes/edges 两个字段。若强制要求传入完整
 * CharacterGraph（含 bookId/maxChapter），单测的 mock 与中间态都要补无意义字段。
 */
export type CharacterGraphView = Pick<CharacterGraph, 'nodes' | 'edges'>
