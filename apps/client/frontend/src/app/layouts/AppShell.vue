<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { RouterLink, RouterView } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { BookMarked, Compass, Search, Settings as SettingsIcon, StickyNote } from 'lucide-vue-next'
import WindowControls from '../components/WindowControls.vue'
import AuthModal from '@/features/auth/components/AuthModal.vue'
import { useAuthModal } from '@/features/auth/useAuthModal'
import { openCommandPalette } from '@/features/command-palette/commandRegistry'
import { useAuthStore } from '@/stores/auth'
import { usePlatform } from '@/platform'
import { useSyncStatus } from '@/features/sync/composables/useSyncStatus'
import { startSyncLifecycle, stopSyncLifecycle } from '@/features/sync/coordinator'

const { t } = useI18n()
const platform = usePlatform()
const auth = useAuthStore()
const sync = useSyncStatus()
// 登录弹窗是全局的：书库里的"上传到云端"等入口也要能把它叫起来。
const authModal = useAuthModal()
const authModalOpen = authModal.visible

/** 同步成功的轻提示（settings.serverSynced），2s 后自动消失。 */
const syncJustSucceeded = ref(false)
let syncFlashTimer: ReturnType<typeof setTimeout> | null = null

/**
 * 胶囊文案。
 *
 * ★ 凭据被吊销时相位不一定是 `auth`（失效也可能发生在 /v1/auth/me 这类请求里）。
 *   这时界面必须以「需重新登录」为准，绝不能留一个绿色的「空闲」让人以为一切正常。
 */
const syncPhaseLabel = computed(() => {
  if (auth.sessionExpired && sync.state.value.phase !== 'auth') return t('sync.auth')
  return t(`sync.${sync.state.value.phase}`)
})

/**
 * 胶囊的悬浮说明：正常时提示「点击立即同步」，失败时**直接显示失败原因**。
 *
 * ★ 这个应用没有落盘日志，用户能看到的只有界面。把 lastError 藏起来等于让
 *   线上故障永远无法自查（本次「点了同步只在推送中/离线之间跳」就是这个后果）。
 */
const syncTooltip = computed(() => {
  const err = sync.state.value.lastError
  const base = auth.isAuthenticated
    ? t('settings.syncNow')
    : auth.sessionExpired
      ? t('settings.syncExpiredHint')
      : t('settings.syncNeedLogin')
  if (err === null) return base
  return `${syncPhaseLabel.value}：${err.message}`
})

const syncDotClass = computed(() => {
  if (auth.sessionExpired) return 'bg-danger'
  switch (sync.state.value.phase) {
    case 'idle':
      return 'bg-success'
    case 'offline':
      return 'bg-warning'
    case 'conflict':
      return 'bg-danger'
    case 'auth':
      return 'bg-danger'
    case 'error':
      return 'bg-danger'
    default:
      return 'bg-info animate-pulse'
  }
})

function flashSynced(): void {
  syncJustSucceeded.value = true
  if (syncFlashTimer !== null) clearTimeout(syncFlashTimer)
  syncFlashTimer = setTimeout(() => {
    syncJustSucceeded.value = false
  }, 2000)
}

async function handleSyncNow(): Promise<void> {
  if (!auth.isAuthenticated) return
  try {
    const result = await sync.syncNow()
    // 有错误时状态区已经显示原因，不再给「已完成同步」的误导性提示。
    if (sync.state.value.lastError === null && result.errors.length === 0) flashSynced()
  } catch {
    // 失败时引擎已把原因写进 sync.state，这里静默即可。
  }
}

onMounted(() => {
  // 同步生命周期：未登录不发请求；登录后 bootstrap + 周期同步（见 features/sync/coordinator.ts）。
  startSyncLifecycle()
  void auth.refreshProfile()
})

onUnmounted(() => {
  stopSyncLifecycle()
  if (syncFlashTimer !== null) clearTimeout(syncFlashTimer)
})

function handleHeaderDblClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  if (target?.closest?.('button, a, input, select, textarea, nav, [data-no-drag]')) return
  void platform.window?.toggleMaximize()
}
</script>

<template>
  <div class="flex h-full flex-col bg-[var(--color-surface)] text-[var(--color-text-primary)]">
    <header
      class="flex min-h-12 shrink-0 select-none items-center justify-between border-b border-[var(--color-border-subtle)] bg-[var(--color-surface)] text-[var(--color-text-primary)]"
      style="--wails-draggable: drag; padding-top: env(safe-area-inset-top, 0px);"
      @dblclick="handleHeaderDblClick"
    >
      <div
        class="flex h-full items-center gap-4 sm:gap-6"
        :class="platform.window?.isMacTrafficLights ? 'pl-20' : 'pl-4 sm:pl-6'"
      >
        <div class="flex items-center gap-2.5">
          <img src="/appicon.png" alt="HPF Reader" class="pointer-events-none h-5 w-5 select-none rounded-md shadow-sm" />
          <span class="text-sm font-semibold tracking-wide">{{ t('app.name') }}</span>
        </div>
        <!-- 宽屏顶部主导航；窄屏/手机自动切换到底部 TabBar -->
        <nav class="hidden items-center gap-1.5 text-sm sm:flex" style="--wails-draggable: no-drag">
          <RouterLink
            to="/"
            class="hpf-press hpf-focus inline-flex min-h-[34px] items-center gap-1.5 rounded-lg px-3 py-1 text-[var(--color-text-secondary)] transition-colors hover:bg-[var(--color-surface-sunken)]/60 hover:text-[var(--color-text-primary)]"
            active-class="!text-[var(--color-text-primary)] font-medium bg-[var(--color-surface-sunken)]"
          >
            <BookMarked aria-hidden="true" class="h-4 w-4" />
            <span>{{ t('app.library') }}</span>
          </RouterLink>
          <RouterLink
            to="/discover"
            class="hpf-press hpf-focus inline-flex min-h-[34px] items-center gap-1.5 rounded-lg px-3 py-1 text-[var(--color-text-secondary)] transition-colors hover:bg-[var(--color-surface-sunken)]/60 hover:text-[var(--color-text-primary)]"
            active-class="!text-[var(--color-text-primary)] font-medium bg-[var(--color-surface-sunken)]"
          >
            <Compass aria-hidden="true" class="h-4 w-4" />
            <span>{{ t('app.discover') }}</span>
          </RouterLink>
          <RouterLink
            to="/notes"
            class="hpf-press hpf-focus inline-flex min-h-[34px] items-center gap-1.5 rounded-lg px-3 py-1 text-[var(--color-text-secondary)] transition-colors hover:bg-[var(--color-surface-sunken)]/60 hover:text-[var(--color-text-primary)]"
            active-class="!text-[var(--color-text-primary)] font-medium bg-[var(--color-surface-sunken)]"
          >
            <StickyNote aria-hidden="true" class="h-4 w-4" />
            <span>{{ t('app.notes') }}</span>
          </RouterLink>
          <RouterLink
            to="/settings"
            class="hpf-press hpf-focus inline-flex min-h-[34px] items-center gap-1.5 rounded-lg px-3 py-1 text-[var(--color-text-secondary)] transition-colors hover:bg-[var(--color-surface-sunken)]/60 hover:text-[var(--color-text-primary)]"
            active-class="!text-[var(--color-text-primary)] font-medium bg-[var(--color-surface-sunken)]"
          >
            <SettingsIcon aria-hidden="true" class="h-4 w-4" />
            <span>{{ t('app.settings') }}</span>
          </RouterLink>
        </nav>
      </div>

      <!-- 可拖拽区域占位 -->
      <div class="h-full min-w-4 flex-1" />

      <!-- 用户状态 / 登录按钮 -->
      <div class="flex items-center gap-2 pr-2 sm:gap-3" style="--wails-draggable: no-drag">
        <!-- 全局命令面板入口胶囊（Ctrl+K） -->
        <button
          type="button"
          data-testid="header-command-palette"
          class="hidden min-h-[30px] items-center gap-2 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2.5 py-0.5 text-xs text-[var(--color-text-secondary)] transition hover:border-[var(--color-accent)] hover:text-[var(--color-text-primary)] md:flex"
          :title="`${t('commandPalette.title')} (Ctrl+K)`"
          @click="openCommandPalette()"
        >
          <Search aria-hidden="true" class="h-3.5 w-3.5 opacity-75" />
          <span class="hidden lg:inline">{{ t('commandPalette.trigger') }}</span>
          <kbd class="rounded border border-[var(--color-border-subtle)] bg-[var(--color-surface-sunken)] px-1 py-0.2 text-[10px] text-[var(--color-text-tertiary)]">
            Ctrl+K
          </kbd>
        </button>
        <!-- 同步状态胶囊：phase 文案走 i18n sync.*，pending 数是待推送 op 数 -->
        <button
          type="button"
          class="flex min-h-[30px] items-center gap-1.5 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2.5 py-0.5 text-xs text-[var(--color-text-secondary)] transition disabled:cursor-default disabled:opacity-60"
          :class="
            auth.isAuthenticated
              ? 'hover:border-[var(--color-accent)] hover:text-[var(--color-accent)]'
              : ''
          "
          :disabled="!auth.isAuthenticated"
          :title="syncTooltip"
          @click="handleSyncNow"
        >
          <span class="h-1.5 w-1.5 rounded-full" :class="syncDotClass" />
          <span>{{ syncPhaseLabel }}</span>
          <span v-if="sync.state.value.pendingCount > 0" class="tabular-nums opacity-80">
            · {{ sync.state.value.pendingCount }}
          </span>
        </button>
        <span v-if="syncJustSucceeded" class="hidden text-xs text-success-fg sm:inline">{{ t('settings.serverSynced') }}</span>
        <button
          v-if="!auth.isAuthenticated"
          type="button"
          data-testid="header-login"
          class="rounded-lg bg-[var(--color-accent)] px-3 py-1.5 text-xs font-semibold text-white shadow-sm transition hover:opacity-90"
          @click="authModal.open()"
        >
          {{ auth.sessionExpired ? t('settings.syncRelogin') : t('auth.login') }}
        </button>
        <div
          v-else
          class="flex min-h-[30px] items-center gap-1.5 rounded-full border border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] px-2.5 py-0.5 text-xs text-[var(--color-text-secondary)]"
          :title="auth.email ?? ''"
        >
          <span class="h-2 w-2 shrink-0 rounded-full bg-success" />
          <span class="hidden max-w-[14ch] truncate sm:inline">{{ auth.email }}</span>
        </div>
      </div>

      <!-- 右侧窗口控制按钮（Windows/Linux 显示，Mac/移动/Web 自动隐藏） -->
      <WindowControls />
    </header>

    <main class="min-h-0 flex-1 overflow-auto">
      <RouterView />
    </main>

    <!-- 窄屏 / 触屏底部主导航 TabBar -->
    <nav
      data-testid="mobile-tabbar"
      aria-label="Primary navigation"
      class="grid shrink-0 grid-cols-4 border-t border-[var(--color-border-subtle)] bg-[var(--color-surface-raised)] sm:hidden"
      style="padding-bottom: env(safe-area-inset-bottom, 0px);"
    >
      <RouterLink
        to="/"
        class="hpf-press flex min-h-[54px] flex-col items-center justify-center gap-1 text-[11px] font-medium text-[var(--color-text-secondary)] transition-colors"
        active-class="!text-[var(--color-accent)]"
      >
        <BookMarked aria-hidden="true" class="h-5 w-5" />
        <span>{{ t('app.library') }}</span>
      </RouterLink>
      <RouterLink
        to="/discover"
        class="hpf-press flex min-h-[54px] flex-col items-center justify-center gap-1 text-[11px] font-medium text-[var(--color-text-secondary)] transition-colors"
        active-class="!text-[var(--color-accent)]"
      >
        <Compass aria-hidden="true" class="h-5 w-5" />
        <span>{{ t('app.discover') }}</span>
      </RouterLink>
      <RouterLink
        to="/notes"
        class="hpf-press flex min-h-[54px] flex-col items-center justify-center gap-1 text-[11px] font-medium text-[var(--color-text-secondary)] transition-colors"
        active-class="!text-[var(--color-accent)]"
      >
        <StickyNote aria-hidden="true" class="h-5 w-5" />
        <span>{{ t('app.notes') }}</span>
      </RouterLink>
      <RouterLink
        to="/settings"
        class="hpf-press flex min-h-[54px] flex-col items-center justify-center gap-1 text-[11px] font-medium text-[var(--color-text-secondary)] transition-colors"
        active-class="!text-[var(--color-accent)]"
      >
        <SettingsIcon aria-hidden="true" class="h-5 w-5" />
        <span>{{ t('app.settings') }}</span>
      </RouterLink>
    </nav>

    <!-- 登录 / 注册弹窗 -->
    <AuthModal
      v-if="authModalOpen"
      @close="authModal.close()"
      @success="authModal.close()"
    />
  </div>
</template>
