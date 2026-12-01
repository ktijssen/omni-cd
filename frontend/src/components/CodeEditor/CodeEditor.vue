<script lang="ts">
import * as monaco from 'monaco-editor'

window.MonacoEnvironment = {
  getWorker() {
    return new Worker(new URL('./editor.worker.ts', import.meta.url), { type: 'module' })
  },
}

/** A CSS colour token of the theme in effect, as #rrggbb[aa] for Monaco. */
function tokenColor(name: string): string {
  const probe = document.createElement('span')
  probe.style.color = `var(${name})`
  document.body.appendChild(probe)
  const parts = (getComputedStyle(probe).color.match(/[\d.]+/g) ?? []).map(Number)
  probe.remove()
  const [r = 0, g = 0, b = 0, a = 1] = parts
  const hex = (n: number) => Math.round(n).toString(16).padStart(2, '0')
  return '#' + hex(r) + hex(g) + hex(b) + (a < 1 ? hex(a * 255) : '')
}

/** Defines the Monaco theme for theme from the CSS tokens in main.css, so the
 *  editor follows the app's colours, and returns its name. */
function defineEditorTheme(theme: string): string {
  const name = 'omnicd-' + theme
  const bg = tokenColor('--bg')
  const syntax = (token: string, v: string) => ({ token, foreground: tokenColor(v).slice(1, 7) })
  monaco.editor.defineTheme(name, {
    base: theme === 'light' ? 'vs' : 'vs-dark',
    inherit: true,
    rules: [
      syntax('type', '--syntax-key'),
      syntax('string', '--syntax-string'),
      syntax('number', '--syntax-constant'),
      syntax('keyword', '--syntax-keyword'),
      { ...syntax('comment', '--text-muted'), fontStyle: 'italic' },
    ],
    colors: {
      'editor.background': bg,
      'editor.foreground': tokenColor('--text-2'),
      'editor.lineHighlightBackground': bg,
      'editorLineNumber.foreground': tokenColor('--text-dim'),
      'editorLineNumber.activeForeground': tokenColor('--text-muted'),
      'editorGutter.background': bg,
      'editorIndentGuide.background1': tokenColor('--border'),
      'editorIndentGuide.activeBackground1': tokenColor('--border-strong'),
      'editorWidget.background': tokenColor('--surface-hover'),
      'editorWidget.border': tokenColor('--border'),
      'editorHoverWidget.background': tokenColor('--surface-hover'),
      'editorHoverWidget.border': tokenColor('--border'),
      'editorStickyScroll.background': bg,
      'scrollbarSlider.background': tokenColor('--surface-3'),
      'scrollbarSlider.hoverBackground': tokenColor('--text-dim'),
    },
  })
  return name
}
</script>

<script setup lang="ts">
import { onWatcherCleanup, useTemplateRef, watch } from 'vue'
import { useTheme } from '@/composables/theme'

const props = defineProps<{
  modelValue: string
  language?: string
  readOnly?: boolean
}>()

const editorEl = useTemplateRef<HTMLDivElement>('editorEl')

let instance: monaco.editor.IStandaloneCodeEditor | undefined

// Monaco's theme is global; follow the app's colour theme.
const { resolved } = useTheme()
const editorTheme = () => defineEditorTheme(resolved.value)
watch(resolved, () => monaco.editor.setTheme(editorTheme()))

watch(
  editorEl,
  (el) => {
    if (!el) return

    const model = monaco.editor.createModel(props.modelValue, props.language ?? 'yaml')

    const created = monaco.editor.create(el, {
      model,
      theme: editorTheme(),
      readOnly: props.readOnly ?? true,
      domReadOnly: props.readOnly ?? true,
      automaticLayout: true,
      fontSize: 13,
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--font-mono'),
      lineNumbersMinChars: 3,
      lineDecorationsWidth: 5,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      renderLineHighlight: 'none',
      contextmenu: false,
    })

    instance = created

    onWatcherCleanup(() => {
      created.dispose()
      model.dispose()
      instance = undefined
    })
  },
  { immediate: true },
)

watch(
  () => props.modelValue,
  (val) => {
    const model = instance?.getModel()
    if (model && model.getValue() !== val) model.setValue(val)
  },
)
</script>

<template>
  <div ref="editorEl" style="width:100%;height:100%;"></div>
</template>
