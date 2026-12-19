import { ref } from 'vue'
import { StarDict } from 'foliate-js/dict.js'

async function inflateRaw(data: Uint8Array): Promise<Uint8Array> {
  const copy = new Uint8Array(data.byteLength)
  copy.set(data)
  const ds = new DecompressionStream('deflate-raw')
  const stream = new Blob([copy]).stream().pipeThrough(ds)
  const buf = await new Response(stream).arrayBuffer()
  return new Uint8Array(buf)
}

/**
 * 零依赖离线本地词典管理器（基于仓内 foliate-js/dict.js 的 StarDict）。
 *
 * - 支持导入标准 StarDict 文件组（.ifo + .idx + .dict 或 .dict.dz，可选 .syn）；
 * - 词典原始字节持久化到 IndexedDB，下次打开应用自动恢复；
 * - 划词时 0 延迟本地查词，不消耗任何 AI token，离线状态完全可用。
 */

export interface LoadedDictMeta {
  id: string
  name: string
  wordCount: number
}

export interface OfflineDictEntry {
  dictName: string
  word: string
  definition: string
}

interface StoredDictBundle {
  id: string
  name: string
  wordCount: number
  ifo: ArrayBuffer
  idx: ArrayBuffer
  dict: ArrayBuffer
  dictIsDz: boolean
  syn?: ArrayBuffer
}

interface ActiveDict {
  meta: LoadedDictMeta
  instance: StarDict
}

const DB_NAME = 'hpf.offlineDict.v1'
const STORE_NAME = 'dicts'

const activeDicts: ActiveDict[] = []
export const loadedDictionaries = ref<LoadedDictMeta[]>([])
let hydrated = false

/** 把 StarDict 词条原始内容（可能含少量 HTML/XDXF 标签）清洗为易读纯文本。 */
export function cleanDictDefinition(raw: string): string {
  return raw
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<\/(p|div|li|tr)>/gi, '\n')
    .replace(/<[^>]+>/g, '')
    .replace(/&nbsp;/gi, ' ')
    .replace(/&lt;/gi, '<')
    .replace(/&gt;/gi, '>')
    .replace(/&amp;/gi, '&')
    .replace(/\r\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

function normalizeQuery(raw: string): string[] {
  const cleaned = raw
    .trim()
    .replace(/^[\s"'“”‘’()[\]{},.;:!?<>《》【】]+|[\s"'“”‘’()[\]{},.;:!?<>《》【】]+$/g, '')
  if (!cleaned) return []
  const lower = cleaned.toLowerCase()
  return lower !== cleaned ? [cleaned, lower] : [cleaned]
}

function openDictDb(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') return Promise.resolve(null)
  return new Promise((resolve) => {
    try {
      const req = indexedDB.open(DB_NAME, 1)
      req.onupgradeneeded = () => {
        const db = req.result
        if (!db.objectStoreNames.contains(STORE_NAME)) {
          db.createObjectStore(STORE_NAME, { keyPath: 'id' })
        }
      }
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
}

async function persistBundle(bundle: StoredDictBundle): Promise<void> {
  const db = await openDictDb()
  if (!db) return
  await new Promise<void>((resolve) => {
    const tx = db.transaction(STORE_NAME, 'readwrite')
    tx.objectStore(STORE_NAME).put(bundle)
    tx.oncomplete = () => resolve()
    tx.onerror = () => resolve()
  })
}

async function readAllBundles(): Promise<StoredDictBundle[]> {
  const db = await openDictDb()
  if (!db) return []
  return new Promise((resolve) => {
    const tx = db.transaction(STORE_NAME, 'readonly')
    const req = tx.objectStore(STORE_NAME).getAll()
    req.onsuccess = () => resolve(Array.isArray(req.result) ? (req.result as StoredDictBundle[]) : [])
    req.onerror = () => resolve([])
  })
}

async function clearDb(): Promise<void> {
  const db = await openDictDb()
  if (!db) return
  await new Promise<void>((resolve) => {
    const tx = db.transaction(STORE_NAME, 'readwrite')
    tx.objectStore(STORE_NAME).clear()
    tx.oncomplete = () => resolve()
    tx.onerror = () => resolve()
  })
}

function makeBlobFile(buf: ArrayBuffer, name: string): File {
  return new File([buf], name)
}

async function mountBundle(bundle: StoredDictBundle): Promise<ActiveDict> {
  const dict = new StarDict()
  await dict.loadIfo(makeBlobFile(bundle.ifo, `${bundle.id}.ifo`))
  await dict.loadIdx(makeBlobFile(bundle.idx, `${bundle.id}.idx`))
  await dict.loadDict(
    makeBlobFile(bundle.dict, bundle.dictIsDz ? `${bundle.id}.dict.dz` : `${bundle.id}.dict`),
    inflateRaw,
  )
  if (bundle.syn) {
    await dict.loadSyn(makeBlobFile(bundle.syn, `${bundle.id}.syn`))
  }
  const meta: LoadedDictMeta = {
    id: bundle.id,
    name: dict.ifo?.bookname?.trim() || bundle.name,
    wordCount: Number(dict.ifo?.wordcount) || bundle.wordCount || 0,
  }
  return { meta, instance: dict }
}

function syncMetaRef(): void {
  loadedDictionaries.value = activeDicts.map((d) => d.meta)
}

/** 从 IndexedDB 恢复已导入的离线词典（幂等，只执行一次）。 */
export async function hydrateOfflineDicts(): Promise<void> {
  if (hydrated) return
  hydrated = true
  const bundles = await readAllBundles()
  for (const b of bundles) {
    try {
      const mounted = await mountBundle(b)
      if (!activeDicts.some((d) => d.meta.id === mounted.meta.id)) {
        activeDicts.push(mounted)
      }
    } catch {
      // 损坏的旧词典条目跳过，不阻断阅读
    }
  }
  syncMetaRef()
}

/**
 * 导入一组 StarDict 文件（需同时包含 .ifo、.idx 与 .dict 或 .dict.dz）。
 * 返回成功载入的词典元数据。
 */
export async function importStarDictFiles(fileList: FileList | File[]): Promise<LoadedDictMeta> {
  const files = Array.from(fileList)
  const ifoFile = files.find((f) => f.name.toLowerCase().endsWith('.ifo'))
  const idxFile = files.find((f) => f.name.toLowerCase().endsWith('.idx'))
  const dictFile = files.find((f) => {
    const lower = f.name.toLowerCase()
    return lower.endsWith('.dict') || lower.endsWith('.dict.dz')
  })
  const synFile = files.find((f) => f.name.toLowerCase().endsWith('.syn'))

  if (!ifoFile || !idxFile || !dictFile) {
    throw new Error('需要同时选择同组 .ifo、.idx 和 .dict（或 .dict.dz）文件')
  }

  const baseName = ifoFile.name.replace(/\.ifo$/i, '')
  const bundle: StoredDictBundle = {
    id: baseName.toLowerCase(),
    name: baseName,
    wordCount: 0,
    ifo: await ifoFile.arrayBuffer(),
    idx: await idxFile.arrayBuffer(),
    dict: await dictFile.arrayBuffer(),
    dictIsDz: dictFile.name.toLowerCase().endsWith('.dz'),
    syn: synFile ? await synFile.arrayBuffer() : undefined,
  }

  const mounted = await mountBundle(bundle)
  bundle.name = mounted.meta.name
  bundle.wordCount = mounted.meta.wordCount
  await persistBundle(bundle)

  const idx = activeDicts.findIndex((d) => d.meta.id === mounted.meta.id)
  if (idx >= 0) activeDicts[idx] = mounted
  else activeDicts.push(mounted)
  syncMetaRef()
  return mounted.meta
}

export async function clearOfflineDicts(): Promise<void> {
  activeDicts.length = 0
  syncMetaRef()
  await clearDb()
}

/** 0 延迟离线查词：遍历所有已载入的 StarDict 词典，返回清洗后的释义列表。 */
export async function lookupOfflineDict(query: string): Promise<OfflineDictEntry[]> {
  if (!hydrated) await hydrateOfflineDicts()
  if (activeDicts.length === 0) return []
  const candidates = normalizeQuery(query)
  if (candidates.length === 0) return []

  const results: OfflineDictEntry[] = []
  for (const active of activeDicts) {
    for (const q of candidates) {
      try {
        const hits = await active.instance.lookup(q)
        if (!Array.isArray(hits) || hits.length === 0) continue
        for (const hit of hits.slice(0, 2)) {
          const text = Array.isArray(hit.data)
            ? hit.data.map(([, content]) => cleanDictDefinition(String(content ?? ''))).filter(Boolean).join('\n')
            : ''
          if (text) {
            results.push({
              dictName: active.meta.name,
              word: hit.word || q,
              definition: text.slice(0, 600),
            })
          }
        }
        if (results.length > 0) break
      } catch {
        // 单本词典查词异常时静默跳过，避免影响阅读
      }
    }
  }
  return results
}
