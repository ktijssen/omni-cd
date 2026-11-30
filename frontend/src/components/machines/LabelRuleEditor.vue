<template>
  <div class="repo-modal-wrap show" @click.self="emit('close')">
    <div class="repo-modal-box" role="dialog" aria-labelledby="lr-title">
      <div id="lr-title" class="repo-modal-title">{{ rule ? 'Edit Label Rule' : 'Add Label Rule' }}</div>
      <p class="lr-help">
        Every machine that sees a matching switch over LLDP (Talos 1.15 or newer) gets these labels in Omni,
        also machines that register later. Labels set on a machine's own static IP entry win over rules.
      </p>

      <div class="repo-form-group">
        <label class="repo-form-label" for="lr-name">Name <span class="lr-req">*</span></label>
        <input id="lr-name" v-model.trim="form.name" class="repo-form-input" maxlength="64" placeholder="e.g. Amsterdam" autocomplete="off" />
      </div>

      <div class="lr-row">
        <div class="repo-form-group">
          <label class="repo-form-label" for="lr-switch">Switch <span class="lr-req">*</span></label>
          <input id="lr-switch" v-model.trim="form.switch" class="repo-form-input lr-mono" list="lr-switches" placeholder="ams-*" autocomplete="off" />
          <datalist id="lr-switches">
            <option v-for="s in switchOptions" :key="s" :value="s" />
          </datalist>
        </div>
        <div class="repo-form-group">
          <label class="repo-form-label" for="lr-port">Port <span class="lr-opt">optional</span></label>
          <input id="lr-port" v-model.trim="form.port" class="repo-form-input lr-mono" placeholder="any port" autocomplete="off" />
        </div>
      </div>
      <div class="lr-hint lr-hint-block">
        Name or chassis ID of the switch, not case-sensitive. <code>*</code> matches any text, e.g.
        <code>ams-*</code> or <code>*-*-tor*</code>.
      </div>

      <div class="repo-form-group">
        <div class="repo-form-label">Labels <span class="lr-req">*</span></div>
        <div v-for="(row, i) in labelRows" :key="i" class="lr-label-row">
          <input
            v-model.trim="row.key"
            class="repo-form-input lr-mono"
            list="lr-label-keys"
            placeholder="key, e.g. site"
            :aria-label="`Label ${i + 1} key`"
            autocomplete="off"
            @change="splitPair(row)"
          />
          <span class="lr-eq">=</span>
          <input
            v-model.trim="row.value"
            class="repo-form-input lr-mono"
            placeholder="value, e.g. ams or {1}"
            :aria-label="`Label ${i + 1} value`"
            autocomplete="off"
          />
          <button type="button" class="lr-remove" :aria-label="`Remove label ${i + 1}`" @click="labelRows.splice(i, 1)">✕</button>
        </div>
        <datalist id="lr-label-keys">
          <option v-for="k in knownLabelKeys" :key="k" :value="k" />
        </datalist>
        <button type="button" class="lr-link" @click="labelRows.push({ key: '', value: '' })">+ Add label</button>
        <div class="lr-hint">
          Values can take parts of the switch port: <code>{switch}</code>, <code>{port}</code>, and
          <code>{1}</code>, <code>{2}</code>, … for what each <code>*</code> matched (switch first, then port).
          Characters a label cannot hold, such as <code>/</code>, become <code>-</code>.
        </div>
      </div>

      <div class="lr-preview">
        <div class="lr-preview-title">
          Matches {{ preview.length }} machine{{ preview.length === 1 ? '' : 's' }} now
          <span v-if="inCluster" class="lr-warn">· {{ inCluster }} in a cluster</span>
        </div>
        <div v-if="!form.switch" class="lr-hint">Enter a switch pattern to see which machines match.</div>
        <div v-else-if="!preview.length" class="lr-hint">
          No machine sees a matching switch right now.
          <template v-if="!switchOptions.length">No machine reports LLDP neighbors yet.</template>
        </div>
        <table v-else class="lr-table">
          <tbody>
            <tr v-for="p in preview.slice(0, 8)" :key="p.machine.id">
              <td>
                {{ p.machine.hostname || p.machine.id }}
                <span v-if="p.machine.cluster" class="lr-muted"> · {{ p.machine.cluster }}</span>
              </td>
              <td>
                <span class="cluster-labels">
                  <span v-for="k in Object.keys(p.labels).sort()" :key="k" class="cluster-label">{{ k }}<template v-if="p.labels[k]">: <span class="cluster-label-value">{{ p.labels[k] }}</span></template></span>
                  <span v-for="k in p.conflicts" :key="'c-' + k" class="cluster-label lr-conflict" title="Different values through different switch ports: not set">{{ k }}: conflict</span>
                </span>
              </td>
            </tr>
          </tbody>
        </table>
        <div v-if="preview.length > 8" class="lr-hint">… and {{ preview.length - 8 }} more</div>
      </div>

      <div v-if="error" class="repo-form-error">{{ error }}</div>
      <div class="repo-form-actions">
        <button class="btn-omni" @click="emit('close')">Cancel</button>
        <button class="btn-omni" :disabled="saving" @click="save">{{ saving ? 'Saving…' : rule ? 'Save' : 'Add' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { LabelRule, Machine } from '@/types'
import { previewRule } from './labelRules'

const props = defineProps<{ rule?: LabelRule; machines: Machine[] }>()
const emit = defineEmits<{ close: [] }>()

const form = reactive({
  name: props.rule?.name ?? '',
  switch: props.rule?.switch ?? '',
  port: props.rule?.port ?? '',
})
const labelRows = reactive<{ key: string; value: string }[]>(
  props.rule
    ? Object.entries(props.rule.labels).sort(([a], [b]) => a.localeCompare(b)).map(([key, value]) => ({ key, value }))
    : [{ key: '', value: '' }],
)

/** Switches seen over LLDP by any machine, for the datalist. */
const switchOptions = computed(() => [...new Set(props.machines.flatMap(m =>
  (m.lldp ?? []).map(n => n.systemName || n.chassisId || '').filter(Boolean)))].sort())

const knownLabelKeys = computed(() =>
  [...new Set(props.machines.flatMap(m => Object.keys(m.labels ?? {})))].sort())

/** Splits "key=value" or "key: value" typed into the key field. */
function splitPair(row: { key: string; value: string }) {
  const m = row.key.match(/^([^=:\s]+)\s*[=:]\s*(.*)$/)
  if (m && !row.value) { row.key = m[1]!; row.value = m[2]!.trim() }
}

function labelsFromRows(): Record<string, string> {
  const out: Record<string, string> = {}
  for (const r of labelRows) if (r.key) out[r.key] = r.value
  return out
}

const preview = computed(() => previewRule(form.switch, form.port, labelsFromRows(), props.machines))
const inCluster = computed(() => preview.value.filter(p => p.machine.cluster).length)

const saving = ref(false)
const error = ref('')

async function save() {
  error.value = ''
  if (!form.name) { error.value = 'Enter a name'; return }
  if (!form.switch) { error.value = 'Enter a switch pattern (use * for every switch)'; return }
  const labels = labelsFromRows()
  if (!Object.keys(labels).length) { error.value = 'Add at least one label'; return }

  const body: LabelRule = { id: props.rule?.id ?? '', name: form.name, switch: form.switch, port: form.port || undefined, labels }
  saving.value = true
  try {
    const r = await fetch('/api/inventory/label-rules', {
      method: props.rule ? 'PUT' : 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    if (!r.ok) {
      const text = (await r.text()).trim()
      try { error.value = JSON.parse(text).error || text } catch { error.value = text || r.statusText }
      return
    }
    emit('close')
  } catch (e) {
    error.value = 'Request failed: ' + (e instanceof Error ? e.message : String(e))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.lr-help { font-size: 12px; color: var(--text-muted); line-height: 1.5; margin: -8px 0 16px; }
.lr-req { color: var(--red); }
.lr-opt { color: var(--text-dim); margin-left: 4px; }
.lr-mono { font-family: 'SF Mono', 'Fira Code', monospace; }
.lr-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.lr-row .repo-form-group { margin-bottom: 0; }
.lr-hint { margin-top: 6px; font-size: 12px; color: var(--text-faint); line-height: 1.5; }
.lr-hint-block { margin: 6px 0 14px; }
.lr-hint code { font-size: 11px; color: var(--text-2); }
.lr-label-row { display: grid; grid-template-columns: 1fr auto 1fr auto; gap: 6px; align-items: center; margin-bottom: 6px; }
.lr-eq { color: var(--text-faint); }
.lr-remove { background: none; border: none; color: var(--text-faint); cursor: pointer; padding: 4px 6px; font-size: 12px; }
.lr-remove:hover { color: var(--red); }
.lr-link { background: none; border: none; padding: 0; color: var(--accent); font-size: 12px; cursor: pointer; font-family: inherit; }
.lr-link:hover { text-decoration: underline; }
.lr-preview { margin: 4px 0 14px; padding: 10px 12px; background: var(--bg-inset); border: 1px solid var(--border); border-radius: 6px; }
.lr-preview-title { font-size: 12px; font-weight: 600; color: var(--text); }
.lr-warn { font-weight: 400; color: var(--orange); }
.lr-muted { color: var(--text-faint); }
.lr-table { width: 100%; border-collapse: collapse; font-size: 12px; margin-top: 6px; }
.lr-table td { padding: 4px 6px 4px 0; vertical-align: top; color: var(--text-2); }
.lr-table td:first-child { white-space: nowrap; padding-right: 12px; }
.lr-table .cluster-labels { margin: 0; }
.lr-conflict { border-color: var(--red); color: var(--red); }
@media (max-width: 520px) { .lr-row { grid-template-columns: 1fr; gap: 0; } }
</style>
