import { describe, expect, it } from 'vitest'
import { configureSyncEngine } from '../../sync/runtime'
import { SESSION_STORAGE_KEY } from '../../sync/session'
import { createMemoryStorage } from '../../sync/storage'
import { filterGraphByChapter, filterGraphByProgress, useCharacterGraph } from '../graphStore'
import type { CharacterGraphEdge, CharacterGraphNode, CharacterGraphView } from '../types'

/**
 * 人物图谱过滤逻辑测试（M6-3）。
 *
 * 重点：**防剧透是硬约束**。
 * 一条第 30 章才出现的关系，在读者只读到第 10 章时被画出来，
 * 等于直接剧透"这两人后来认识" —— 这是信任级别的 bug。
 * 所以 maxChapter 过滤必须宁可少画，不可多画。
 */

function node(over: Partial<CharacterGraphNode> & { id: string }): CharacterGraphNode {
  return { canonical: over.id, kind: 'person', chapterCount: 1, firstChapter: 0, ...over }
}

function edge(over: Partial<CharacterGraphEdge> & { id: string }): CharacterGraphEdge {
  return {
    from: 'a',
    to: 'b',
    relType: 'kinship',
    relLabel: '亲属',
    confidence: 0.9,
    firstChapter: 0,
    source: 'llm',
    ...over,
  }
}

function graph(nodes: CharacterGraphNode[], edges: CharacterGraphEdge[]): CharacterGraphView {
  return { nodes, edges }
}

describe('filterGraphByChapter（maxChapter 防剧透过滤）', () => {
  it('★ 晚于 maxChapter 首次出现的关系被过滤掉', () => {
    const g = graph(
      // c 在已读范围内尚未出场（chapterCount: 0），只被 e2 引用 ——
      // e2 被过滤后 c 必须跟着消失，否则图谱会冒出一个"还没登场的人"。
      [node({ id: 'a' }), node({ id: 'b' }), node({ id: 'c', chapterCount: 0 })],
      [
        edge({ id: 'e1', from: 'a', to: 'b', firstChapter: 3 }),
        edge({ id: 'e2', from: 'b', to: 'c', firstChapter: 20 }),
      ],
    )
    const out = filterGraphByChapter(g, 10)
    expect(out.edges.map((e) => e.id)).toEqual(['e1'])
    expect(out.nodes.map((n) => n.id).sort()).toEqual(['a', 'b'])
  })

  it('★ firstChapter 恰好等于 maxChapter 的边保留（边界含端点）', () => {
    const g = graph([node({ id: 'a' }), node({ id: 'b' })], [edge({ id: 'e1', firstChapter: 10 })])
    expect(filterGraphByChapter(g, 10).edges).toHaveLength(1)
    expect(filterGraphByChapter(g, 9).edges).toHaveLength(0)
  })

  it('未被边引用但已出场（chapterCount > 0）的孤立节点保留', () => {
    const g = graph([node({ id: 'solo', chapterCount: 2 }), node({ id: 'ghost', chapterCount: 0 })], [])
    const out = filterGraphByChapter(g, 5)
    expect(out.nodes.map((n) => n.id)).toEqual(['solo'])
  })

  it('★ 悬挂边防护：边引用了不存在的节点时丢弃该边（不崩）', () => {
    const g = graph([node({ id: 'a' })], [edge({ id: 'bad', from: 'a', to: 'missing', firstChapter: 1 })])
    const out = filterGraphByChapter(g, 10)
    expect(out.edges).toHaveLength(0)
    // a 没有被任何可见边引用，但 chapterCount > 0 所以保留。
    expect(out.nodes.map((n) => n.id)).toEqual(['a'])
  })

  it('空态：nodes/edges 为空数组时返回空图谱（后端流水线未完成是正常情况）', () => {
    const out = filterGraphByChapter({ nodes: [], edges: [] }, 10)
    expect(out.nodes).toEqual([])
    expect(out.edges).toEqual([])
  })

  it('★ 容错：nodes/edges 缺失（非数组）时按空处理，不抛异常', () => {
    // 后端契约未冻结期间，响应体可能缺字段 —— UI 不能因此白屏。
    const out = filterGraphByChapter({} as CharacterGraphView, 10)
    expect(out.nodes).toEqual([])
    expect(out.edges).toEqual([])
  })

  it('不修改入参（避免调用方数据被悄悄改动）', () => {
    const nodes = [node({ id: 'a' }), node({ id: 'b' })]
    const edges = [edge({ id: 'e1', firstChapter: 99 })]
    const g = graph(nodes, edges)
    filterGraphByChapter(g, 1)
    expect(g.nodes).toHaveLength(2)
    expect(g.edges).toHaveLength(1)
  })
})

describe('filterGraphByProgress（全书进度 0..1 防剧透过滤，不依赖目录）', () => {
  it('★ 晚于当前全书进度首次出现的人物与关系被过滤掉', () => {
    const g = graph(
      [
        node({ id: 'a', firstProgress: 0.05 }),
        node({ id: 'b', firstProgress: 0.2 }),
        node({ id: 'c', firstProgress: 0.65, chapterCount: 2 }),
      ],
      [
        edge({ id: 'e1', from: 'a', to: 'b', firstProgress: 0.25 }),
        edge({ id: 'e2', from: 'b', to: 'c', firstProgress: 0.7 }),
      ],
    )
    const out = filterGraphByProgress(g, 0.3)
    expect(out.edges.map((e) => e.id)).toEqual(['e1'])
    expect(out.nodes.map((n) => n.id).sort()).toEqual(['a', 'b'])
  })

  it('★ 边界含端点：firstProgress 恰好等于 maxProgress 的边保留', () => {
    const g = graph(
      [node({ id: 'a', firstProgress: 0.1 }), node({ id: 'b', firstProgress: 0.3 })],
      [edge({ id: 'e1', from: 'a', to: 'b', firstProgress: 0.3 })],
    )
    expect(filterGraphByProgress(g, 0.3).edges).toHaveLength(1)
    expect(filterGraphByProgress(g, 0.29).edges).toHaveLength(0)
  })
})

describe('useCharacterGraph（鉴权刷新与失效处理）', () => {
  it('★ access token 过期时自动刷新并成功加载图谱，不显示 invalid or expired token', async () => {
    let validAccess = 'fresh-access'
    let validRefresh = 'refresh-1'
    let refreshCalls = 0
    const json = (status: number, body: unknown) =>
      new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json' },
      })

    const fetchImpl = ((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const auth = new Headers(init?.headers ?? {}).get('Authorization') ?? ''
      if (url.includes('/v1/auth/refresh')) {
        refreshCalls += 1
        const body = JSON.parse(String(init?.body ?? '{}')) as { refreshToken?: string }
        if (body.refreshToken !== validRefresh) {
          return Promise.resolve(json(401, { code: 'unauthorized', message: 'invalid or expired token' }))
        }
        validRefresh = 'refresh-2'
        validAccess = 'fresh-access-2'
        return Promise.resolve(
          json(200, {
            accessToken: validAccess,
            refreshToken: validRefresh,
            expiresIn: 3600,
            user: { id: 'u1', email: 'a@b.c' },
          }),
        )
      }
      if (url.includes('/character-graph')) {
        if (auth !== `Bearer ${validAccess}`) {
          return Promise.resolve(json(401, { code: 'unauthorized', message: 'invalid or expired token' }))
        }
        return Promise.resolve(
          json(200, {
            bookId: 'book-1',
            maxChapter: 5,
            nodes: [node({ id: 'n1', canonical: '林黛玉' })],
            edges: [],
          }),
        )
      }
      if (url.includes('/v1/ai/jobs')) {
        return Promise.resolve(json(200, []))
      }
      return Promise.resolve(json(404, { code: 'not_found', message: 'not found' }))
    }) as typeof fetch

    const storage = createMemoryStorage({
      [SESSION_STORAGE_KEY]: JSON.stringify({
        accessToken: 'expired-access',
        refreshToken: 'refresh-1',
        expiresIn: 3600,
        userId: 'u1',
        email: 'a@b.c',
        expiresAt: Date.now() - 60_000,
      }),
    })
    configureSyncEngine({ baseUrl: 'http://fake.test', storage, fetchImpl })

    const store = useCharacterGraph(
      () => 'book-1',
      () => 5,
    )
    await store.reload()

    expect(refreshCalls).toBe(1)
    expect(store.authError.value).toBe(false)
    expect(store.error.value).toBe('')
    expect(store.nodes.value.map((n) => n.canonical)).toEqual(['林黛玉'])
  })

  it('刷新凭据已失效（401）时设置 authError=true，不把原始 invalid or expired token 暴露到 error', async () => {
    const json = (status: number, body: unknown) =>
      new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json' },
      })

    const fetchImpl = ((input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/v1/auth/refresh') || url.includes('/character-graph')) {
        return Promise.resolve(json(401, { code: 'unauthorized', message: 'invalid or expired token' }))
      }
      return Promise.resolve(json(404, {}))
    }) as typeof fetch

    const storage = createMemoryStorage({
      [SESSION_STORAGE_KEY]: JSON.stringify({
        accessToken: 'expired-access',
        refreshToken: 'revoked-refresh',
        expiresIn: 3600,
        userId: 'u1',
        email: 'a@b.c',
        expiresAt: Date.now() - 60_000,
      }),
    })
    configureSyncEngine({ baseUrl: 'http://fake.test', storage, fetchImpl })

    const store = useCharacterGraph(
      () => 'book-1',
      () => 5,
    )
    await store.reload()

    expect(store.authError.value).toBe(true)
    expect(store.error.value).toBe('')
  })

  it('未登录时直接置 authError=true，不发无谓请求', async () => {
    let calls = 0
    const fetchImpl = (() => {
      calls += 1
      return Promise.resolve(new Response('{}', { status: 401 }))
    }) as typeof fetch
    configureSyncEngine({ baseUrl: 'http://fake.test', storage: createMemoryStorage(), fetchImpl })

    const store = useCharacterGraph(
      () => 'book-1',
      () => 5,
    )
    await store.reload()

    expect(calls).toBe(0)
    expect(store.authError.value).toBe(true)
    expect(store.error.value).toBe('')
  })
})
