<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import CharacterGraphPanel from './components/CharacterGraphPanel.vue'

const route = useRoute()

const bookId = computed(() => String(route.params.bookId ?? ''))
const initialChapter = computed(() => {
  const raw = Number(route.query.maxChapter)
  return Number.isFinite(raw) && raw >= 0 ? Math.floor(raw) : 9999
})
</script>

<template>
  <main class="h-screen w-screen overflow-hidden bg-[var(--color-surface)] text-[var(--color-text-primary)]">
    <CharacterGraphPanel
      :book-id="bookId"
      :current-chapter-index="initialChapter"
      standalone
    />
  </main>
</template>
