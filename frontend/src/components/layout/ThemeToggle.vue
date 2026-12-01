<template>
  <div ref="rootEl" class="theme-menu" @keydown.esc="close(true)">
    <button
      ref="buttonEl"
      type="button"
      class="theme-menu-btn"
      :title="`Theme: ${current.label}`"
      :aria-label="`Theme: ${current.label}`"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="open = !open"
    >
      <span class="theme-menu-icon" v-html="current.icon"></span>
      <svg class="theme-menu-caret" :class="{ open }" width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
        <path d="M2 3.5 5 6.5 8 3.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
      </svg>
    </button>

    <div v-if="open" class="theme-menu-list" role="menu" aria-label="Theme">
      <button
        v-for="o in options"
        :key="o.mode"
        type="button"
        role="menuitemradio"
        class="theme-menu-item"
        :class="{ active: mode === o.mode }"
        :aria-checked="mode === o.mode"
        @click="choose(o.mode)"
      >
        <span class="theme-menu-icon" v-html="o.icon"></span>
        <span class="theme-menu-label">{{ o.label }}</span>
        <span v-if="mode === o.mode" class="theme-menu-check" aria-hidden="true">✓</span>
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useTheme, type ThemeMode } from '@/composables/theme'

const { mode, setMode } = useTheme()

const sun = `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/></svg>`
const moon = `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>`
const dim = `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18z" fill="currentColor"/></svg>`
const monitor = `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="3" width="20" height="14" rx="2"/><path d="M8 21h8M12 17v4"/></svg>`

const options: { mode: ThemeMode; label: string; icon: string }[] = [
  { mode: 'light', label: 'Light', icon: sun },
  { mode: 'dark', label: 'Dark', icon: moon },
  { mode: 'dim', label: 'Dim', icon: dim },
  { mode: 'system', label: 'System', icon: monitor },
]
const current = computed(() => options.find(o => o.mode === mode.value) ?? options[2]!)

const open = ref(false)
const rootEl = ref<HTMLElement | null>(null)
const buttonEl = ref<HTMLButtonElement | null>(null)

function close(refocus = false) {
  if (!open.value) return
  open.value = false
  if (refocus) buttonEl.value?.focus()
}

function choose(m: ThemeMode) {
  setMode(m)
  close(true)
}

// Close when clicking anywhere outside the menu.
function onDocClick(e: MouseEvent) {
  if (open.value && rootEl.value && !rootEl.value.contains(e.target as Node)) close()
}
onMounted(() => document.addEventListener('click', onDocClick))
onUnmounted(() => document.removeEventListener('click', onDocClick))
</script>

<style scoped>
.theme-menu { position: relative; }
.theme-menu-btn {
  display: flex; align-items: center; gap: 4px;
  height: 30px; padding: 0 8px; border: 1px solid var(--border); border-radius: 8px;
  background: var(--surface); color: var(--text-muted); cursor: pointer;
  transition: border-color 0.15s, color 0.15s;
}
.theme-menu-btn:hover, .theme-menu-btn[aria-expanded="true"] { border-color: var(--accent); color: var(--text); }
.theme-menu-btn:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
.theme-menu-icon { display: flex; align-items: center; }
.theme-menu-caret { transition: transform 0.15s; }
.theme-menu-caret.open { transform: rotate(180deg); }
.theme-menu-list {
  position: absolute; top: calc(100% + 6px); right: 0; z-index: 300;
  min-width: 140px; padding: 4px;
  background: var(--surface-2); border: 1px solid var(--border); border-radius: 8px;
  box-shadow: var(--shadow-dropdown);
}
.theme-menu-item {
  display: flex; align-items: center; gap: 8px; width: 100%;
  padding: 7px 10px; border: none; border-radius: 5px; background: none;
  font: inherit; font-size: 13px; color: var(--text-muted); text-align: left; cursor: pointer;
  transition: background 0.15s, color 0.15s;
}
.theme-menu-item:hover, .theme-menu-item:focus-visible { background: var(--surface-3); color: var(--text); outline: none; }
.theme-menu-item.active { color: var(--accent-text); }
.theme-menu-label { flex: 1; }
.theme-menu-check { font-size: 12px; }
</style>
