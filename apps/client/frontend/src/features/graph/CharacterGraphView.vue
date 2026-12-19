<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import CharacterGraphPanel from './components/CharacterGraphPanel.vue'

const route = useRoute()

const bookId = computed(() => String(route.params.bookId ?? ''))

function parseInitialProgress(): number {
  const rawProg = Number(route.query.maxProgress)
  if (Number.isFinite(rawProg) && rawProg >= 0 && rawProg <= 1) {
    return rawProg
  }
  return 1
}

const liveProgress = ref<number>(parseInitialProgress())

function progressStorageKey(id: string): string {
  return `hpf.graph.progress.v1.${id}`
}

function readStoredProgress(id: string): number | null {
  if (!id) return null
  try {
    const raw = window.localStorage.getItem(progressStorageKey(id))
    if (raw === null) return null
    const v = Number(raw)
    return Number.isFinite(v) && v >= 0 && v <= 1 ? v : null
  } catch {
    return null
  }
}

watch(
  () => [route.params.bookId, route.query.maxProgress] as const,
  () => {
    const stored = readStoredProgress(bookId.value)
    liveProgress.value = stored ?? parseInitialProgress()
  },
)

function handleStorage(e: StorageEvent): void {
  if (!bookId.value || e.key !== progressStorageKey(bookId.value) || e.newValue === null) return
  const v = Number(e.newValue)
  if (Number.isFinite(v) && v >= 0 && v <= 1) {
    liveProgress.value = v
  }
}

onMounted(() => {
  window.addEventListener('storage', handleStorage)
})

onBeforeUnmount(() => {
  window.removeEventListener('storage', handleStorage)
})
</script>

<template>
  <main class="h-screen w-screen overflow-hidden bg-[var(--color-surface)] text-[var(--color-text-primary)]">
    <CharacterGraphPanel
      :book-id="bookId"
      :current-progress="liveProgress"
      standalone
    />
  </main>
</template>
