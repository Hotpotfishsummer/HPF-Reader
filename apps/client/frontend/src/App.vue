<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, RouterView } from 'vue-router'
import AppShell from './app/layouts/AppShell.vue'
import ReaderLayout from './app/layouts/ReaderLayout.vue'
import CommandPaletteModal from './features/command-palette/CommandPaletteModal.vue'

const route = useRoute()

// 阅读页与独立人物关系图谱窗口均使用无导航壳的独立布局，避免重复挂载 SyncCoordinator。
const isReader = computed(() => route.name === 'reader')
const isStandaloneWindow = computed(() => route.name === 'character-graph')
</script>

<template>
  <ReaderLayout v-if="isReader" />
  <RouterView v-else-if="isStandaloneWindow" />
  <AppShell v-else />
  <CommandPaletteModal v-if="!isStandaloneWindow" />
</template>
