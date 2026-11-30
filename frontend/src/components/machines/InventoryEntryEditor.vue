<template>
  <div class="repo-modal-wrap show" @click.self="emit('close')">
    <div class="repo-modal-box" role="dialog" aria-labelledby="inv-title">
      <div id="inv-title" class="repo-modal-title">{{ title }}</div>

      <!-- Opened from a registered machine: configure one of its interfaces. -->
      <template v-if="machine">
        <div class="inv-machine">
          <div class="inv-machine-name">{{ machine.hostname || machine.id }}</div>
          <div class="inv-machine-sub">{{ machine.id }}</div>
        </div>
        <p class="inv-help">
          Omni CD sends this static network configuration to the machine as a machine config patch.
          Omni applies it right away while the machine is not in a cluster (Talos 1.12 or newer),
          and it stays in the machine's config when it joins one.
        </p>

        <div class="repo-form-group">
          <label class="repo-form-label" for="inv-link">Interface <span class="inv-req">*</span></label>
          <select id="inv-link" v-model="form.mac" class="repo-form-input inv-mono">
            <option v-for="l in machineLinks" :key="l.mac" :value="l.mac">
              {{ l.name }} · {{ l.mac }} · {{ l.up ? 'up' : 'down' }}{{ l.description ? ' · ' + l.description : '' }}
            </option>
          </select>
        </div>
      </template>

      <!-- Planning a machine that may not exist yet: identify it by MAC or LLDP. -->
      <template v-else>
        <p class="inv-help">
          When a matching machine registers with Omni, Omni CD sends it this static network configuration
          as a machine config patch. Omni applies it right away, before the machine joins a cluster
          (Talos 1.12 or newer). Machines that are already in a cluster are never changed.
        </p>

        <div class="repo-form-group">
          <div class="repo-form-label">Identify the machine by</div>
          <div class="page-size-bar inv-mode">
            <button type="button" class="btn-omni" :class="{ active: form.mode === 'mac' }" @click="form.mode = 'mac'">MAC address</button>
            <button type="button" class="btn-omni" :class="{ active: form.mode === 'lldp' }" @click="form.mode = 'lldp'">Switch port (LLDP)</button>
          </div>
        </div>

        <div v-if="form.mode === 'mac'" class="repo-form-group">
          <label class="repo-form-label" for="inv-mac">MAC address <span class="inv-req">*</span></label>
          <input
            id="inv-mac"
            v-model.trim="form.mac"
            class="repo-form-input inv-mono"
            list="inv-macs"
            placeholder="aa:bb:cc:dd:ee:ff"
            autocomplete="off"
          />
          <datalist id="inv-macs">
            <option v-for="o in macOptions" :key="o.mac" :value="o.mac">{{ o.label }}</option>
          </datalist>
          <div v-if="matchedMachine" class="inv-hint">
            Registered: <b>{{ matchedMachine.hostname || matchedMachine.id }}</b>
            <template v-if="matchedMachine.cluster"> — in cluster {{ matchedMachine.cluster }}, so it will not be changed</template>
          </div>
          <div v-else-if="form.mac && macValid" class="inv-hint">Not registered with Omni yet — the patch is sent when it is.</div>
        </div>

        <template v-else>
          <div class="inv-row">
            <div class="repo-form-group">
              <label class="repo-form-label" for="inv-sw">Switch <span class="inv-req">*</span></label>
              <input id="inv-sw" v-model.trim="form.lldpSwitch" class="repo-form-input inv-mono" list="inv-switches" placeholder="leaf-01" autocomplete="off" />
              <datalist id="inv-switches">
                <option v-for="sw in switchOptions" :key="sw" :value="sw" />
              </datalist>
            </div>
            <div class="repo-form-group">
              <label class="repo-form-label" for="inv-port">Port <span class="inv-req">*</span></label>
              <input id="inv-port" v-model.trim="form.lldpPort" class="repo-form-input inv-mono" list="inv-ports" placeholder="Ethernet12" autocomplete="off" />
              <datalist id="inv-ports">
                <option v-for="p in portOptions" :key="p.port" :value="p.port">{{ p.label }}</option>
              </datalist>
            </div>
          </div>
          <div class="inv-hint inv-hint-block">
            <template v-if="matchedMachine">
              Seen on <b>{{ matchedMachine.hostname || matchedMachine.id }}</b>
              <template v-if="matchedMachine.cluster"> — in cluster {{ matchedMachine.cluster }}, so it will not be changed</template>
            </template>
            <template v-else>
              The switch's system name or chassis ID, and the port ID or description, as the switch announces
              them over LLDP. Machines report LLDP from Talos 1.15.
            </template>
          </div>
        </template>

        <div class="repo-form-group">
          <label class="repo-form-label" for="inv-if">
            Interface <span class="inv-opt">optional — the NIC that gets the IP</span>
          </label>
          <input
            id="inv-if"
            v-model.trim="form.iface"
            class="repo-form-input inv-mono"
            list="inv-ifaces"
            maxlength="15"
            :placeholder="form.mode === 'lldp' ? 'the NIC cabled to the switch port' : 'the NIC with the MAC above'"
            autocomplete="off"
          />
          <datalist id="inv-ifaces">
            <option v-for="l in matchedMachine?.links ?? []" :key="l.name" :value="l.name">{{ l.mac }}{{ l.up ? ' · up' : ' · down' }}</option>
          </datalist>
          <div class="inv-hint">
            <template v-if="!form.iface && form.mode === 'lldp'">The IP goes on the NIC cabled to that switch port.</template>
            <template v-else-if="!form.iface">The IP goes on the NIC with the MAC above.</template>
            <template v-else-if="matchedMachine && !matchedMachine.links?.some(l => l.name === form.iface)">
              {{ matchedMachine.hostname || matchedMachine.id }} has no interface {{ form.iface }} — it has
              {{ (matchedMachine.links ?? []).map(l => l.name).join(', ') }}.
            </template>
            <template v-else>The IP goes on {{ form.iface }}, e.g. a second port next to the NIC used to identify the machine.</template>
          </div>
        </div>
      </template>

      <div class="repo-form-group">
        <label class="repo-form-label" for="inv-name">
          Hostname <span class="inv-opt">optional</span>
        </label>
        <input id="inv-name" v-model.trim="form.name" class="repo-form-input inv-mono" maxlength="64" placeholder="e.g. node-a1" autocomplete="off" />
        <div class="inv-hint">
          <template v-if="!form.name">Without a hostname the machine keeps the one Talos gives it.</template>
          <template v-else-if="!hostnameValid">Use lowercase letters, digits, '-' and '.' only.</template>
          <template v-else>Set as the machine's hostname, together with the static IP, before it joins a cluster.</template>
        </div>
      </div>

      <div class="inv-row">
        <div class="repo-form-group">
          <label class="repo-form-label" for="inv-addr">Address with prefix <span class="inv-req">*</span></label>
          <input id="inv-addr" v-model.trim="form.address" class="repo-form-input inv-mono" placeholder="10.0.12.11/24" autocomplete="off" />
        </div>
        <div class="repo-form-group">
          <label class="repo-form-label" for="inv-gw">Gateway</label>
          <input id="inv-gw" v-model.trim="form.gateway" class="repo-form-input inv-mono" placeholder="10.0.12.1" autocomplete="off" />
        </div>
      </div>

      <div class="repo-form-group">
        <label class="repo-form-label" for="inv-dns">DNS servers <span class="inv-opt">comma-separated, optional</span></label>
        <input id="inv-dns" v-model="form.dns" class="repo-form-input inv-mono" placeholder="1.1.1.1, 1.0.0.1" autocomplete="off" />
      </div>

      <div class="repo-form-group">
        <div class="repo-form-label">Labels <span class="inv-opt">optional — set on the machine in Omni, e.g. for machine classes</span></div>
        <div v-for="(row, i) in labelRows" :key="i" class="inv-label-row">
          <input
            v-model.trim="row.key"
            class="repo-form-input inv-mono"
            list="inv-label-keys"
            placeholder="key, e.g. rack"
            :aria-label="`Label ${i + 1} key`"
            autocomplete="off"
            @change="splitPair(row)"
          />
          <span class="inv-label-eq">=</span>
          <input
            v-model.trim="row.value"
            class="repo-form-input inv-mono"
            placeholder="value, e.g. a1"
            :aria-label="`Label ${i + 1} value`"
            autocomplete="off"
          />
          <button type="button" class="inv-label-remove" :aria-label="`Remove label ${i + 1}`" @click="labelRows.splice(i, 1)">✕</button>
        </div>
        <datalist id="inv-label-keys">
          <option v-for="k in knownLabelKeys" :key="k" :value="k" />
        </datalist>
        <button type="button" class="inv-link" @click="labelRows.push({ key: '', value: '' })">+ Add label</button>
      </div>

      <div v-if="error" class="repo-form-error">{{ error }}</div>
      <div class="repo-form-actions">
        <button class="btn-omni" @click="emit('close')">Cancel</button>
        <button class="btn-omni" :disabled="saving" @click="save">{{ saving ? 'Saving…' : isEdit ? 'Save' : machine ? 'Set Static IP' : 'Add' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { InventoryEntry, LLDPNeighbor, Machine } from '@/types'

const props = defineProps<{
  entry?: InventoryEntry
  /** Set when opened from a registered machine: pick one of its interfaces. */
  machine?: Machine
  machines: Machine[]
  /** MACs already used by other entries. */
  usedMacs: string[]
}>()
const emit = defineEmits<{ close: [] }>()

const isEdit = computed(() => !!props.entry)
const title = computed(() => {
  if (props.machine) return isEdit.value ? 'Edit Static IP' : 'Set Static IP'
  return isEdit.value ? 'Edit Machine' : 'Add Machine'
})

/** The machine's interfaces with a MAC, up links first. */
const machineLinks = computed(() =>
  [...(props.machine?.links ?? [])].filter(l => l.mac).sort((a, b) => Number(b.up) - Number(a.up)),
)

/**
 * Defaults for a new entry from a registered machine: its hostname, its first
 * up interface, and the address and gateway it has now (usually from DHCP),
 * so keeping the current address is one click.
 */
function machineDefaults(m: Machine): Partial<InventoryEntry> {
  const addrs = m.addresses ?? []
  const address = addrs.find(a => !a.includes(':')) ?? addrs[0] ?? ''
  const gateway = (m.defaultGateways ?? []).find(g => g.includes(':') === address.includes(':')) ?? ''
  return { name: m.hostname || '', mac: machineLinks.value[0]?.mac ?? '', address, gateway }
}

const src: Partial<InventoryEntry> = props.entry ?? (props.machine ? machineDefaults(props.machine) : {})
const form = reactive({
  name: src.name ?? '',
  mode: (src.lldp ? 'lldp' : 'mac') as 'mac' | 'lldp',
  mac: src.mac ?? '',
  lldpSwitch: src.lldp?.switch ?? '',
  lldpPort: src.lldp?.port ?? '',
  iface: props.machine ? '' : (src.interface ?? ''),
  address: src.address ?? '',
  gateway: src.gateway ?? '',
  dns: (src.nameservers ?? []).join(', '),
})

function normMac(s: string): string {
  const hex = s.toLowerCase().replace(/[^0-9a-f]/g, '')
  return hex.length === 12 ? hex.match(/../g)!.join(':') : ''
}
const macValid = computed(() => normMac(form.mac) !== '')

function lldpMatches(n: LLDPNeighbor, sw: string, port: string): boolean {
  const swOk = (n.systemName ?? '').toLowerCase() === sw.toLowerCase() || (n.chassisId ?? '').toLowerCase() === sw.toLowerCase()
  return swOk && (n.portId === port || (!!n.portDescription && n.portDescription === port))
}

/** The registered machine the form currently identifies, if any. */
const matchedMachine = computed(() => {
  if (form.mode === 'lldp') {
    if (!form.lldpSwitch || !form.lldpPort) return undefined
    return props.machines.find(m => (m.lldp ?? []).some(n => lldpMatches(n, form.lldpSwitch, form.lldpPort)))
  }
  const mac = normMac(form.mac)
  if (!mac) return undefined
  return props.machines.find(m => (m.links ?? []).some(l => normMac(l.mac ?? '') === mac))
})

/** Switches seen over LLDP by any machine, for the datalist. */
const switchOptions = computed(() => [...new Set(props.machines.flatMap(m =>
  (m.lldp ?? []).map(n => n.systemName || n.chassisId || '').filter(Boolean)))].sort())

/** Ports of the chosen switch seen by any machine, for the datalist. */
const portOptions = computed(() => props.machines.flatMap(m => (m.lldp ?? [])
  .filter(n => !form.lldpSwitch || [n.systemName, n.chassisId].some(x => (x ?? '').toLowerCase() === form.lldpSwitch.toLowerCase()))
  .map(n => ({ port: n.portId ?? '', label: `${m.hostname || m.id} · ${n.link}${n.portDescription ? ' · ' + n.portDescription : ''}` })))
  .filter(p => p.port))

/** MACs of registered machines that are not planned yet, for the datalist. */
const macOptions = computed(() => {
  const used = new Set(props.usedMacs)
  return props.machines.flatMap(m => (m.links ?? [])
    .filter(l => l.mac && !used.has(normMac(l.mac)))
    .map(l => ({ mac: l.mac!, label: `${m.hostname || m.id} · ${l.name}${m.cluster ? ' · in cluster' : ''}` })))
})

// ── Labels ─────────────────────────────────────────────────────────────

const labelRows = reactive<{ key: string; value: string }[]>(
  Object.entries(src.labels ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([key, value]) => ({ key, value })),
)

/** Label keys already used on machines, for the datalist. */
const knownLabelKeys = computed(() =>
  [...new Set(props.machines.flatMap(m => Object.keys(m.labels ?? {})))].sort())

/** Splits "key=value" or "key: value" typed into the key field. */
function splitPair(row: { key: string; value: string }) {
  const m = row.key.match(/^([^=:\s]+)\s*[=:]\s*(.*)$/)
  if (m && !row.value) { row.key = m[1]!; row.value = m[2]!.trim() }
}

function labelsFromRows(): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const r of labelRows) if (r.key) out[r.key] = r.value
  return Object.keys(out).length ? out : undefined
}

/** RFC 1123 hostname, as the server checks it (it lower-cases the input). */
const hostnameValid = computed(() => {
  const h = form.name.toLowerCase()
  return h.length <= 64 && h.split('.').every(l => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(l))
})

const saving = ref(false)
const error = ref('')

async function save() {
  error.value = ''
  const lldp = !props.machine && form.mode === 'lldp'
  if (form.name && !hostnameValid.value) { error.value = "The hostname may only contain lowercase letters, digits, '-' and '.'"; return }
  if (lldp && (!form.lldpSwitch || !form.lldpPort)) { error.value = 'Enter the switch and the port'; return }
  if (!lldp && !macValid.value) { error.value = 'Enter a MAC address like aa:bb:cc:dd:ee:ff'; return }
  if (!/\/\d+$/.test(form.address)) { error.value = 'Enter the address with its prefix length, e.g. 10.0.12.11/24'; return }

  const body: InventoryEntry = {
    id: props.entry?.id ?? '',
    name: form.name.trim() || undefined,
    mac: lldp ? undefined : form.mac,
    lldp: lldp ? { switch: form.lldpSwitch, port: form.lldpPort } : undefined,
    // From a machine page the dropdown picks the NIC itself (by its MAC).
    interface: props.machine ? undefined : (form.iface || undefined),
    address: form.address,
    gateway: form.gateway || undefined,
    nameservers: form.dns.split(/[\s,]+/).filter(Boolean),
    labels: labelsFromRows(),
  }
  saving.value = true
  try {
    const r = await fetch('/api/inventory', {
      method: isEdit.value ? 'PUT' : 'POST',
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
.inv-help { font-size: 12px; color: var(--text-muted); line-height: 1.5; margin: -8px 0 16px; }
.inv-mode { display: flex; gap: 6px; }
.inv-label-row { display: grid; grid-template-columns: 1fr auto 1fr auto; gap: 6px; align-items: center; margin-bottom: 6px; }
.inv-label-eq { color: var(--text-faint); }
.inv-label-remove { background: none; border: none; color: var(--text-faint); cursor: pointer; padding: 4px 6px; font-size: 12px; }
.inv-label-remove:hover { color: var(--red); }
.inv-link { background: none; border: none; padding: 0; color: var(--accent); font-size: 12px; cursor: pointer; font-family: inherit; }
.inv-link:hover { text-decoration: underline; }
.inv-hint-block { margin: -6px 0 14px; line-height: 1.5; }
.inv-machine { margin: -10px 0 14px; padding: 10px 12px; background: var(--bg-inset); border: 1px solid var(--border); border-radius: 6px; }
.inv-machine-name { font-size: 13px; font-weight: 600; color: var(--text-strong); }
.inv-machine-sub { font-family: 'SF Mono', 'Fira Code', monospace; font-size: 11px; color: var(--text-faint); margin-top: 2px; }
.inv-machine + .inv-help { margin-top: 0; }
.inv-req { color: var(--red); }
.inv-opt { color: var(--text-dim); margin-left: 4px; }
.inv-mono { font-family: 'SF Mono', 'Fira Code', monospace; }
.inv-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.inv-hint { margin-top: 6px; font-size: 12px; color: var(--text-faint); }
@media (max-width: 520px) { .inv-row { grid-template-columns: 1fr; gap: 0; } }
</style>
