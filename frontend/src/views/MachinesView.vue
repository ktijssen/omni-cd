<template>
  <div class="container">
    <!-- ── Detail ─────────────────────────────────────────────────────── -->
    <template v-if="selectedId">
      <div class="header" style="border-bottom:none;">
        <div class="breadcrumb">
          <RouterLink to="/machines" class="breadcrumb-link">Machines</RouterLink>
          <span class="breadcrumb-sep">/</span>
          <span class="breadcrumb-current">{{ selected ? displayName(selected) : selectedId }}</span>
        </div>
        <div style="margin-left:auto;display:flex;gap:8px;">
          <button
            v-if="selected && isAdmin && !entryFor(selected) && !selected.cluster"
            class="btn-omni"
            @click="openEditor(undefined, selected)"
          >Set static IP</button>
          <a
            v-if="selected && omniBase"
            class="btn-omni"
            style="text-decoration:none"
            :href="omniBase + '/machine/' + selected.id"
            target="_blank"
          >Open in Omni &#8599;</a>
        </div>
      </div>

      <div v-if="!selected" class="placeholder-page">
        <div class="placeholder-icon mc-placeholder-icon" v-html="machineIconSVG"></div>
        <div class="placeholder-title">Machine not found</div>
        <div class="placeholder-sub">{{ selectedId }} is not registered with Omni (anymore).</div>
      </div>

      <template v-else>
        <div class="info-row mc-detail-grid">
          <div class="info-card">
            <div class="info-card-header">
              <span class="info-card-title">Overview</span>
              <span :class="['badge', statusOf(selected).badge]">{{ statusOf(selected).label }}</span>
            </div>
            <dl class="mc-dl">
              <dt>UUID</dt><dd class="mono">{{ selected.id }}</dd>
              <dt>Hostname</dt><dd>{{ selected.hostname || '—' }}</dd>
              <dt>Cluster</dt>
              <dd>
                <RouterLink v-if="selected.cluster" :to="`/clusters/${encodeURIComponent(selected.cluster)}`" class="mc-link">{{ selected.cluster }}</RouterLink>
                <template v-else>—</template>
                <span v-if="selected.role" class="mc-muted"> · {{ roleLabel(selected.role) }}</span>
              </dd>
              <dt>Talos</dt>
              <dd>
                {{ selected.talosVersion || '—' }}
                <span v-if="selected.initialTalosVersion && selected.initialTalosVersion !== selected.talosVersion" class="mc-muted">
                  (registered with {{ selected.initialTalosVersion }})
                </span>
              </dd>
              <dt>Installed</dt><dd>{{ selected.installed ? 'Yes' : 'No (running from boot media)' }}</dd>
              <dt>Arch</dt><dd>{{ selected.arch || '—' }}</dd>
              <dt>Platform</dt><dd>{{ platformText(selected) }}</dd>
              <dt v-if="selected.powerState">Power</dt><dd v-if="selected.powerState">{{ selected.powerState === 'on' ? 'On' : 'Off' }}</dd>
              <dt>Security</dt><dd>{{ securityText(selected) }}</dd>
              <dt>Registered</dt>
              <dd>
                <span v-if="selected.createdAt" :title="fmtDateTime(selected.createdAt)">{{ ago(selected.createdAt) }}</span>
                <template v-else>—</template>
              </dd>
            </dl>
            <div v-if="selected.lastError" class="mc-error">{{ selected.lastError }}</div>
          </div>

          <div class="info-card">
            <div class="info-card-header"><span class="info-card-title">Hardware</span></div>
            <dl class="mc-dl">
              <dt>CPU</dt>
              <dd>
                <div v-for="(c, i) in selected.cpus ?? []" :key="i">
                  {{ c.description || c.manufacturer || 'CPU' }}
                  <span class="mc-muted">· {{ c.cores ?? '?' }} cores / {{ c.threads ?? '?' }} threads<template v-if="c.frequencyMHz"> · {{ (c.frequencyMHz / 1000).toFixed(1) }} GHz</template></span>
                </div>
                <template v-if="!(selected.cpus ?? []).length">—</template>
              </dd>
              <dt>Memory</dt>
              <dd>
                {{ selected.memoryMB ? fmtMemory(selected.memoryMB) : '—' }}
                <span v-if="(selected.memoryModules ?? []).length" class="mc-muted">
                  · {{ selected.memoryModules!.length }} module{{ selected.memoryModules!.length === 1 ? '' : 's' }}
                </span>
              </dd>
              <dt>Disks</dt><dd>{{ disksSummary(selected) }}</dd>
            </dl>
            <div v-if="(selected.memoryModules ?? []).length" class="mc-sub-list">
              <div v-for="(mm, i) in selected.memoryModules" :key="i">
                {{ fmtMemory(mm.sizeMB) }}<span v-if="mm.description" class="mc-muted"> · {{ mm.description }}</span>
              </div>
            </div>
          </div>
        </div>

        <div v-if="entryFor(selected)" class="info-card mc-section">
          <div class="info-card-header">
            <span class="info-card-title">Static network · Omni CD</span>
            <span :class="['badge', invBadge(entryFor(selected)!).cls]">{{ invBadge(entryFor(selected)!).label }}</span>
          </div>
          <dl class="mc-dl">
            <dt>Hostname</dt>
            <dd class="mono">
              <template v-if="entryFor(selected)!.name">{{ entryFor(selected)!.name }}</template>
              <span v-else class="mc-muted">not set (Talos default)</span>
            </dd>
            <dt>Interface</dt>
            <dd class="mono">
              {{ entryFor(selected)!.interface || matchLinkFor(selected, entryFor(selected)!) || '—' }}
              <span class="mc-muted">· identified by {{ identifierOf(entryFor(selected)!) }}</span>
            </dd>
            <dt>Address</dt><dd class="mono">{{ entryFor(selected)!.address }}</dd>
            <dt>Gateway</dt><dd class="mono">{{ entryFor(selected)!.gateway || '—' }}</dd>
            <dt>DNS</dt><dd class="mono">{{ (entryFor(selected)!.nameservers ?? []).join(', ') || '—' }}</dd>
            <dt>Labels</dt>
            <dd>
              <span v-if="!Object.keys(entryFor(selected)!.labels ?? {}).length" class="mc-muted">—</span>
              <span v-else class="cluster-labels">
                <span v-for="[k, v] in Object.entries(entryFor(selected)!.labels ?? {}).sort(([a], [b]) => a.localeCompare(b))" :key="k" class="cluster-label">{{ k }}<template v-if="v">: <span class="cluster-label-value">{{ v }}</span></template></span>
              </span>
            </dd>
            <dt>Status</dt><dd>{{ entryFor(selected)!.status.message || '—' }}</dd>
          </dl>
          <div v-if="isAdmin" class="mc-actions">
            <!-- MAC entries edit with this machine's interface picker; LLDP entries keep their switch port. -->
            <button class="btn-omni" @click="openEditor(entryFor(selected), entryFor(selected)!.lldp ? undefined : selected)">Edit</button>
            <button class="btn-omni" @click="deleteTarget = entryFor(selected)!">Remove</button>
          </div>
          <details v-if="entryFor(selected)!.patch" class="mc-patch">
            <summary>Config patch sent to Omni</summary>
            <pre>{{ entryFor(selected)!.patch }}</pre>
          </details>
        </div>

        <div class="info-card mc-section">
          <div class="info-card-header">
            <span class="info-card-title">Network</span>
            <button
              v-if="isAdmin && selected.connected && selected.lldpStatus !== 'unavailable'"
              class="btn-omni"
              style="margin-left:auto"
              :disabled="lldpRefreshing"
              title="Read the LLDP neighbors from the machine now. They are otherwise read when the machine connects, reboots or a link changes, and every 30 minutes."
              @click="refreshLLDP(selected.id)"
            >{{ lldpRefreshing ? 'Reading…' : 'Refresh LLDP' }}</button>
          </div>
          <dl class="mc-dl">
            <dt>Addresses</dt><dd class="mono">{{ (selected.addresses ?? []).join(', ') || '—' }}</dd>
            <dt>Gateways</dt><dd class="mono">{{ (selected.defaultGateways ?? []).join(', ') || '—' }}</dd>
            <dt>Omni address</dt><dd class="mono">{{ selected.managementAddress || '—' }}</dd>
            <dt>LLDP</dt><dd>{{ lldpText(selected) }}</dd>
          </dl>
          <table v-if="(selected.links ?? []).length" class="mc-table">
            <thead><tr><th>Interface</th><th>MAC</th><th>Link</th><th>Speed</th><th v-if="(selected.lldp ?? []).length">Switch port (LLDP)</th><th>Description</th></tr></thead>
            <tbody>
              <tr v-for="l in selected.links" :key="l.name">
                <td class="mono">{{ l.name }}</td>
                <td class="mono">{{ l.mac || '—' }}</td>
                <td><span :class="l.up ? 'mc-up' : 'mc-down'">{{ l.up ? 'Up' : 'Down' }}</span></td>
                <td>{{ fmtSpeed(l.speedMbps) }}</td>
                <td v-if="(selected.lldp ?? []).length" class="mono">
                  <div v-for="(n, i) in (selected.lldp ?? []).filter(n => n.link === l.name)" :key="i" :title="n.systemDescription || ''">
                    {{ n.systemName || n.chassisId }} · {{ n.portId }}<span v-if="n.portDescription && n.portDescription !== n.portId" class="mc-muted"> ({{ n.portDescription }})</span>
                  </div>
                  <span v-if="!(selected.lldp ?? []).some(n => n.link === l.name)" class="mc-muted">—</span>
                </td>
                <td class="mc-muted">{{ l.description || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="info-card mc-section">
          <div class="info-card-header"><span class="info-card-title">Disks</span></div>
          <table v-if="shownDisks.length" class="mc-table">
            <thead><tr><th>Device</th><th>Size</th><th>Type</th><th>Model</th><th>Serial</th><th>WWID</th></tr></thead>
            <tbody>
              <tr v-for="d in shownDisks" :key="d.path" :class="{ 'mc-virtual': d.virtual }">
                <td class="mono">
                  {{ d.path }}
                  <span v-if="d.systemDisk" class="mc-tag">system</span>
                  <span v-if="d.readonly" class="mc-tag">read-only</span>
                  <span v-if="d.virtual" class="mc-tag">virtual</span>
                </td>
                <td>{{ fmtBytes(d.sizeBytes) }}</td>
                <td>{{ [d.type, d.transport].filter(Boolean).join(' · ') || '—' }}</td>
                <td>{{ d.model || '—' }}</td>
                <td class="mono">{{ d.serial || '—' }}</td>
                <td class="mono mc-wrap">{{ d.wwid || '—' }}</td>
              </tr>
            </tbody>
          </table>
          <div v-else class="mc-muted">No physical disks reported.</div>
          <button v-if="virtualDisks(selected).length" class="mc-toggle" @click="showVirtual = !showVirtual">
            {{ showVirtual ? 'Hide' : 'Show' }} {{ virtualDisks(selected).length }} virtual volume{{ virtualDisks(selected).length === 1 ? '' : 's' }}
            <span class="mc-muted">(device-mapper, NVMe-oF)</span>
          </button>
        </div>

        <div class="info-card mc-section">
          <div class="info-card-header"><span class="info-card-title">Labels &amp; Image</span></div>
          <dl class="mc-dl">
            <dt>Labels</dt>
            <dd>
              <span v-if="!labelEntries(selected).length">—</span>
              <span v-else class="cluster-labels">
                <span
                  v-for="[k, v] in labelEntries(selected)"
                  :key="k"
                  class="cluster-label"
                  :title="labelSource(selected, k) ? 'Set by Omni CD: ' + labelSource(selected, k) : ''"
                >{{ k }}<template v-if="v">: <span class="cluster-label-value">{{ v }}</span></template><span v-if="labelSource(selected, k)" class="mc-label-src">{{ labelSource(selected, k) }}</span></span>
              </span>
            </dd>
            <dt>Schematic</dt><dd class="mono mc-wrap">{{ selected.schematicId || '—' }}</dd>
            <dt>Extensions</dt><dd>{{ (selected.extensions ?? []).join(', ') || '—' }}</dd>
            <dt>Kernel args</dt><dd class="mono mc-wrap">{{ (selected.kernelArgs ?? []).join(' ') || '—' }}</dd>
          </dl>
        </div>
      </template>
    </template>

    <!-- ── List ───────────────────────────────────────────────────────── -->
    <template v-else>
      <div class="header" style="border-bottom:none;flex-direction:column;align-items:stretch;gap:8px;">
        <h1 style="font-size:18px;font-weight:600;color:var(--text-strong);letter-spacing:-0.3px;">Machines</h1>
        <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
          <input
            v-model="search"
            type="text"
            class="mc-search"
            placeholder="Search hostname, UUID, MAC, IP, serial, label…"
          />
          <button v-if="isAdmin && state?.omniConfigured" class="btn-omni" @click="openEditor()">Add Machine</button>
          <button v-if="isAdmin && state?.omniConfigured" class="btn-omni" @click="ruleEditing = {}">Add Label Rule</button>
          <div class="page-size-bar mc-filters">
            <button
              v-for="f in filters"
              :key="f.key"
              class="btn-omni"
              :class="{ active: filter === f.key }"
              @click="filter = f.key"
            >{{ f.label }} <span class="mc-count">{{ f.count }}</span></button>
          </div>
        </div>
      </div>

      <div v-if="state?.omniConfigured && waitingEntries.length && !selectedId" class="mc-planned">
        <div class="mc-planned-title">
          Waiting for registration <span class="mc-count">{{ waitingEntries.length }}</span>
        </div>
        <div class="mc-planned-sub">Static IPs whose machine (by MAC address or switch port) has not registered yet. They are applied as soon as it registers with Omni.</div>
        <div class="mc-table-wrap">
          <table class="cluster-list-table" style="margin-top:0">
            <thead>
              <tr>
                <th>Hostname</th>
                <th>Identified by</th>
                <th>Interface</th>
                <th>Address</th>
                <th>Gateway</th>
                <th>Labels</th>
                <th>Status</th>
                <th v-if="isAdmin"></th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="e in waitingEntries"
                :key="e.id"
                class="cluster-list-row"
                :data-status="invBadge(e).row"
              >
                <td class="cluster-list-name">
                  <template v-if="e.name">{{ e.name }}</template>
                  <span v-else class="mc-unnamed">{{ entryLabel(e) }}</span>
                </td>
                <td class="mono">
                  {{ identifierOf(e) }}
                  <div class="mc-small mc-muted">{{ e.lldp ? 'switch port (LLDP)' : 'MAC address' }}</div>
                </td>
                <td class="mono">
                  <template v-if="e.interface">{{ e.interface }}</template>
                  <span v-else class="mc-muted">{{ e.lldp ? 'NIC on switch port' : 'NIC with MAC' }}</span>
                </td>
                <td class="mono">{{ e.address }}</td>
                <td class="mono">{{ e.gateway || '—' }}</td>
                <td>
                  <span v-if="!Object.keys(e.labels ?? {}).length" class="mc-muted">—</span>
                  <span v-else class="cluster-labels">
                    <span v-for="[k, v] in Object.entries(e.labels ?? {}).sort(([a], [b]) => a.localeCompare(b))" :key="k" class="cluster-label">{{ k }}<template v-if="v">: <span class="cluster-label-value">{{ v }}</span></template></span>
                  </span>
                </td>
                <td :title="e.status.message">
                  <span :class="['badge', invBadge(e).cls]" style="margin-left:0">{{ invBadge(e).label }}</span>
                  <div v-if="showMessage(e)" class="mc-small mc-inv-msg">{{ e.status.message }}</div>
                </td>
                <td v-if="isAdmin" class="cluster-list-actions" @click.stop>
                  <button class="btn-omni mc-small-btn" @click="openEditor(e)">Edit</button>
                  <button class="btn-omni mc-small-btn" @click="deleteTarget = e">Remove</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="state?.omniConfigured && labelRules.length" class="mc-planned">
        <div class="mc-planned-title">
          Label rules <span class="mc-count">{{ labelRules.length }}</span>
        </div>
        <div class="mc-planned-sub">Labels set on every machine that sees a matching switch over LLDP (Talos 1.15 or newer).</div>
        <div class="mc-table-wrap">
          <table class="cluster-list-table" style="margin-top:0">
            <thead>
              <tr>
                <th>Name</th>
                <th>Switch</th>
                <th>Port</th>
                <th>Labels</th>
                <th>Machines</th>
                <th v-if="isAdmin"></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in labelRules" :key="r.id" class="cluster-list-row" :data-status="ruleConflicts(r) ? 'failed' : r.machines.length ? 'success' : 'unmanaged'">
                <td class="cluster-list-name">{{ r.name }}</td>
                <td class="mono">{{ r.switch }}</td>
                <td class="mono"><template v-if="r.port">{{ r.port }}</template><span v-else class="mc-muted">any</span></td>
                <td>
                  <span class="cluster-labels">
                    <span v-for="[k, v] in Object.entries(r.labels).sort(([a], [b]) => a.localeCompare(b))" :key="k" class="cluster-label">{{ k }}<template v-if="v">: <span class="cluster-label-value">{{ v }}</span></template></span>
                  </span>
                </td>
                <td :title="r.machines.map(m => m.hostname || m.id).join('\n')">
                  {{ r.machines.length }}
                  <span v-if="r.machines.some(m => m.cluster)" class="mc-muted mc-small"> · {{ r.machines.filter(m => m.cluster).length }} in cluster</span>
                  <div v-if="ruleConflicts(r)" class="mc-small mc-rule-conflict">
                    {{ ruleConflicts(r) }} with conflicting values (not set)
                  </div>
                </td>
                <td v-if="isAdmin" class="cluster-list-actions" @click.stop>
                  <button class="btn-omni mc-small-btn" @click="ruleEditing = { rule: r }">Edit</button>
                  <button class="btn-omni mc-small-btn" @click="ruleDeleteTarget = r">Remove</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="!state?.omniConfigured" class="placeholder-page">
        <div class="placeholder-icon">🔌</div>
        <div class="placeholder-title">Please configure an Omni Instance first in Settings/Instances</div>
      </div>

      <div v-else-if="!machines.length" class="placeholder-page">
        <div class="placeholder-icon mc-placeholder-icon" v-html="machineIconSVG"></div>
        <div class="placeholder-title">No machines</div>
        <div class="placeholder-sub">
          Machines appear here as soon as they register with Omni.<br />
          Use <b>Add Machine</b> to give a machine a static IP before it boots.
        </div>
      </div>

      <template v-else>
        <div class="mc-table-wrap">
          <table class="cluster-list-table">
            <thead>
              <tr>
                <th>Machine</th>
                <th>Status</th>
                <th>Cluster</th>
                <th>CPU</th>
                <th>Memory</th>
                <th>Disks</th>
                <th>Network</th>
                <th>Talos</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="m in visible"
                :key="m.id"
                class="cluster-list-row clickable"
                :data-status="statusOf(m).row"
                @click="router.push(`/machines/${m.id}`)"
              >
                <td class="cluster-list-name">
                  <div>{{ m.hostname || '—' }}</div>
                  <div class="mc-uuid">{{ m.id }}</div>
                </td>
                <td><span :class="['badge', statusOf(m).badge]" style="margin-left:0">{{ statusOf(m).label }}</span></td>
                <td>
                  <RouterLink v-if="m.cluster" :to="`/clusters/${encodeURIComponent(m.cluster)}`" class="mc-link" @click.stop>{{ m.cluster }}</RouterLink>
                  <span v-else class="mc-muted">—</span>
                  <div v-if="m.role" class="mc-muted mc-small">{{ roleLabel(m.role) }}</div>
                </td>
                <td>
                  {{ cpuSummary(m) }}
                  <div v-if="m.arch" class="mc-muted mc-small">{{ m.arch }}</div>
                </td>
                <td>{{ m.memoryMB ? fmtMemory(m.memoryMB) : '—' }}</td>
                <td>{{ disksSummary(m) }}</td>
                <td>
                  <div class="mono">
                    {{ primaryAddress(m) }}
                    <span
                      v-if="entryFor(m)"
                      class="mc-tag"
                      :class="`mc-tag-${staticTag(entryFor(m)!).tone}`"
                      :title="`Static ${entryFor(m)!.address}: ${entryFor(m)!.status.message || invBadge(entryFor(m)!).label}`"
                    >{{ staticTag(entryFor(m)!).text }}</span>
                  </div>
                  <div class="mc-muted mc-small mono" :title="macs(m).join('\n')">
                    {{ macs(m)[0] || '' }}<template v-if="macs(m).length > 1"> +{{ macs(m).length - 1 }}</template>
                  </div>
                </td>
                <td>{{ m.talosVersion || '—' }}</td>
              </tr>
              <tr v-if="!visible.length">
                <td colspan="8" class="mc-muted" style="padding:16px 12px">No machines match.</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </template>

    <InventoryEntryEditor
      v-if="editing"
      :entry="editing.entry"
      :machine="editing.machine"
      :machines="machines"
      :used-macs="inventory.filter(e => e.id !== editing?.entry?.id && e.mac).map(e => e.mac!)"
      @close="editing = null"
    />

    <LabelRuleEditor
      v-if="ruleEditing"
      :rule="ruleEditing.rule"
      :machines="machines"
      @close="ruleEditing = null"
    />

    <div v-if="ruleDeleteTarget" class="repo-modal-wrap show" @click.self="ruleDeleteTarget = null">
      <div class="repo-modal-box">
        <div class="repo-modal-title">Remove Label Rule</div>
        <div style="font-size:13px;color:var(--text);margin-bottom:14px;line-height:1.5;">
          Remove the label rule <b>{{ ruleDeleteTarget.name }}</b>?
          <template v-if="ruleDeleteTarget.machines.length">
            Its labels are removed from {{ ruleDeleteTarget.machines.length }} machine{{ ruleDeleteTarget.machines.length === 1 ? '' : 's' }}
            in Omni, unless another rule or a static IP entry sets them.
          </template>
        </div>
        <div v-if="deleteError" class="repo-form-error" style="margin:0 0 12px">{{ deleteError }}</div>
        <div class="repo-form-actions" style="margin-top:0">
          <button class="btn-omni" @click="ruleDeleteTarget = null">Cancel</button>
          <button class="btn-omni" :disabled="deleting" @click="doDeleteRule">{{ deleting ? 'Removing…' : 'Remove' }}</button>
        </div>
      </div>
    </div>

    <div v-if="deleteTarget" class="repo-modal-wrap show" @click.self="deleteTarget = null">
      <div class="repo-modal-box">
        <div class="repo-modal-title">Remove Machine</div>
        <div style="font-size:13px;color:var(--text);margin-bottom:14px;line-height:1.5;">
          Remove <b>{{ entryLabel(deleteTarget) }}</b> from the inventory?
          <template v-if="deleteTarget.status.machineId && machineInCluster(deleteTarget.status.machineId)">
            The machine is in a cluster, so its network patch stays in Omni until it leaves the cluster.
          </template>
          <template v-else-if="deleteTarget.status.machineId">
            Its network patch is removed from Omni and the machine falls back to its default network
            configuration (usually DHCP).
          </template>
        </div>
        <div v-if="deleteError" class="repo-form-error" style="margin:0 0 12px">{{ deleteError }}</div>
        <div class="repo-form-actions" style="margin-top:0">
          <button class="btn-omni" @click="deleteTarget = null">Cancel</button>
          <button class="btn-omni" :disabled="deleting" @click="doDelete">{{ deleting ? 'Removing…' : 'Remove' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useAppStore } from '@/stores/appStore'
import { useAuthStore } from '@/stores/authStore'
import type { InventoryEntry, InventoryEntryView, LabelRule, LabelRuleView, Machine } from '@/types'
import { machineIconSVG } from '@/assets/icons'
import InventoryEntryEditor from '@/components/machines/InventoryEntryEditor.vue'
import LabelRuleEditor from '@/components/machines/LabelRuleEditor.vue'

const appStore = useAppStore()
const authStore = useAuthStore()
const isAdmin = computed(() => authStore.isAdmin())
const route = useRoute()
const router = useRouter()

const state = computed(() => appStore.state)
const machines = computed<Machine[]>(() =>
  [...(state.value?.machines ?? [])].sort((a, b) =>
    (a.hostname || a.id).localeCompare(b.hostname || b.id)),
)
const omniBase = computed(() => (state.value?.omniEndpoint || '').replace(/\/$/, ''))

const selectedId = computed(() => (route.params.id as string) || '')
const selected = computed(() => machines.value.find(m => m.id === selectedId.value))

// ── Inventory (static IP assignments) ───────────────────────────────────────

const inventory = computed<InventoryEntryView[]>(() =>
  [...(state.value?.inventory ?? [])].sort((a, b) => entryLabel(a).localeCompare(entryLabel(b))),
)

/** The entry's name, else the hostname of its machine, else its MAC. */
function entryLabel(e: InventoryEntryView): string {
  if (e.name) return e.name
  const m = e.status.machineId ? byId.value.get(e.status.machineId) : undefined
  return m?.hostname || identifierOf(e)
}

function macsOf(m: Machine): Set<string> {
  return new Set((m.links ?? []).map(l => (l.mac ?? '').toLowerCase()).filter(Boolean))
}

/** The inventory entry for a registered machine, by match or by MAC. */
function entryFor(m: Machine): InventoryEntryView | undefined {
  return inventory.value.find(e => e.status.machineId === m.id) ?? inventory.value.find(e => matchLinkFor(m, e) !== '')
}

/** How an entry finds its machine: the MAC, or "switch · port". */
function identifierOf(e: InventoryEntry): string {
  return e.lldp ? `${e.lldp.switch} · ${e.lldp.port}` : (e.mac ?? '')
}

/** The machine's interface through which the entry identifies it, or "". */
function matchLinkFor(m: Machine, e: InventoryEntry): string {
  if (e.lldp) {
    const sw = e.lldp.switch.toLowerCase()
    const n = (m.lldp ?? []).find(n =>
      ((n.systemName ?? '').toLowerCase() === sw || (n.chassisId ?? '').toLowerCase() === sw) &&
      (n.portId === e.lldp!.port || (!!n.portDescription && n.portDescription === e.lldp!.port)))
    return n?.link ?? ''
  }
  return e.mac && macsOf(m).has(e.mac) ? linkNameFor(m, e.mac) : ''
}

const byId = computed(() => new Map(machines.value.map(m => [m.id, m])))
function machineInCluster(id: string): boolean { return !!byId.value.get(id)?.cluster }

const INV_BADGES: Record<string, { label: string; cls: string; row: string }> = {
  waiting: { label: 'Waiting for machine', cls: 'badge-unmanaged', row: 'unmanaged' },
  pending: { label: 'Pending', cls: 'badge-syncing', row: 'syncing' },
  configured: { label: 'Patch applied', cls: 'badge-running', row: 'syncing' },
  active: { label: 'Active', cls: 'badge-success', row: 'success' },
  'in-cluster': { label: 'In cluster — not applied', cls: 'badge-outofsync', row: 'outofsync' },
  unsupported: { label: 'Talos too old', cls: 'badge-outofsync', row: 'outofsync' },
  conflict: { label: 'Conflict', cls: 'badge-failed', row: 'failed' },
  error: { label: 'Error', cls: 'badge-failed', row: 'failed' },
}
function invBadge(e: InventoryEntryView) { return INV_BADGES[e.status.state] ?? INV_BADGES.pending }
function linkNameFor(m: Machine, mac: string): string {
  return (m.links ?? []).find(l => (l.mac ?? '').toLowerCase() === mac)?.name ?? ''
}

/** Entries not tied to one registered machine: not registered yet, or a conflict. */
const waitingEntries = computed(() => inventory.value.filter(e => !e.status.machineId))

/** Short tag for a machine's static IP in the machine list. */
function staticTag(e: InventoryEntryView): { text: string; tone: 'ok' | 'busy' | 'warn' } {
  switch (e.status.state) {
    case 'active': return { text: 'static', tone: 'ok' }
    case 'pending':
    case 'configured': return { text: 'static · pending', tone: 'busy' }
    default: return { text: 'static · ' + invBadge(e).label.toLowerCase(), tone: 'warn' }
  }
}

function showMessage(e: InventoryEntryView): boolean {
  return ['in-cluster', 'unsupported', 'conflict', 'error'].includes(e.status.state)
}

/** machine is set when the editor is opened from a machine's detail page. */
const editing = ref<{ entry?: InventoryEntry; machine?: Machine } | null>(null)
function openEditor(entry?: InventoryEntry, machine?: Machine) {
  editing.value = { entry, machine }
}

const deleteTarget = ref<InventoryEntryView | null>(null)
const deleting = ref(false)
const deleteError = ref('')
watch(deleteTarget, () => { deleteError.value = '' })

// ── Label rules ─────────────────────────────────────────────────────────

const labelRules = computed<LabelRuleView[]>(() => state.value?.labelRules ?? [])
const ruleEditing = ref<{ rule?: LabelRule } | null>(null)
const ruleDeleteTarget = ref<LabelRuleView | null>(null)
watch(ruleDeleteTarget, () => { deleteError.value = '' })

/** "2 machines" with a conflicting key, or "" when there are none. */
function ruleConflicts(r: LabelRuleView): string {
  const n = r.machines.filter(m => (m.conflicts ?? []).length).length
  return n ? `${n} machine${n === 1 ? '' : 's'}` : ''
}

/** Where Omni CD's value of a machine label comes from, or "" for labels set elsewhere. */
function labelSource(m: Machine, key: string): string {
  const e = entryFor(m)
  if (e && e.labels && key in e.labels) return 'static IP entry'
  const rules = labelRules.value.filter(r => r.machines.some(rm =>
    rm.id === m.id && key in rm.labels && !(rm.conflicts ?? []).includes(key) && !(rm.overridden ?? []).includes(key)))
  return rules.length ? 'rule: ' + rules.map(r => r.name).join(', ') : ''
}

async function doDeleteRule() {
  if (!ruleDeleteTarget.value) return
  deleting.value = true
  try {
    const r = await fetch('/api/inventory/label-rules', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: ruleDeleteTarget.value.id }),
    })
    if (!r.ok) {
      const text = (await r.text()).trim()
      try { deleteError.value = JSON.parse(text).error || text } catch { deleteError.value = text || r.statusText }
      return
    }
    ruleDeleteTarget.value = null
  } catch (e) {
    deleteError.value = 'Request failed: ' + (e instanceof Error ? e.message : String(e))
  } finally {
    deleting.value = false
  }
}

async function doDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    const r = await fetch('/api/inventory', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: deleteTarget.value.id }),
    })
    if (!r.ok) {
      const text = (await r.text()).trim()
      try { deleteError.value = JSON.parse(text).error || text } catch { deleteError.value = text || r.statusText }
      return
    }
    deleteTarget.value = null
  } catch (e) {
    deleteError.value = 'Request failed: ' + (e instanceof Error ? e.message : String(e))
  } finally {
    deleting.value = false
  }
}

// ── Status ──────────────────────────────────────────────────────────────

type FilterKey = 'all' | 'available' | 'cluster' | 'disconnected'

interface StatusView { key: Exclude<FilterKey, 'all'> | 'other'; label: string; badge: string; row: string }

function statusOf(m: Machine): StatusView {
  if (!m.connected) {
    return m.powerState === 'off'
      ? { key: 'disconnected', label: 'Powered off', badge: 'badge-unmanaged', row: 'unmanaged' }
      : { key: 'disconnected', label: 'Disconnected', badge: 'badge-failed', row: 'failed' }
  }
  if (m.cluster) return { key: 'cluster', label: 'In cluster', badge: 'badge-success', row: 'success' }
  if (m.available) return { key: 'available', label: 'Available', badge: 'badge-running', row: 'syncing' }
  return { key: 'other', label: m.maintenance ? 'Maintenance' : 'Not available', badge: 'badge-outofsync', row: 'outofsync' }
}

const filter = ref<FilterKey>('all')
const search = ref('')

const filters = computed(() => {
  const count = (k: FilterKey) => machines.value.filter(m => statusOf(m).key === k).length
  return [
    { key: 'all' as const, label: 'All', count: machines.value.length },
    { key: 'available' as const, label: 'Available', count: count('available') },
    { key: 'cluster' as const, label: 'In cluster', count: count('cluster') },
    { key: 'disconnected' as const, label: 'Disconnected', count: count('disconnected') },
  ]
})

/** Every value a machine can be found by, lower-cased. */
function haystack(m: Machine): string {
  return [
    m.id, m.hostname, m.cluster, m.talosVersion, m.arch, m.platform, m.managementAddress,
    ...(m.addresses ?? []),
    ...(m.links ?? []).flatMap(l => [l.name, l.mac]),
    ...(m.lldp ?? []).flatMap(n => [n.systemName, n.chassisId, n.portId, n.portDescription]),
    ...(m.disks ?? []).flatMap(d => [d.serial, d.wwid, d.model]),
    ...(m.cpus ?? []).map(c => c.description),
    ...Object.entries(m.labels ?? {}).map(([k, v]) => `${k}=${v}`),
  ].filter(Boolean).join(' ').toLowerCase()
}

const visible = computed(() => {
  const q = search.value.trim().toLowerCase()
  return machines.value.filter(m =>
    (filter.value === 'all' || statusOf(m).key === filter.value) &&
    (!q || q.split(/\s+/).every(term => haystack(m).includes(term))),
  )
})

// ── Formatting ──────────────────────────────────────────────────────────

function displayName(m: Machine): string { return m.hostname || m.id }

function roleLabel(role: string): string {
  return role === 'controlplane' ? 'Control plane' : 'Worker'
}

function fmtMemory(mb: number): string {
  return mb >= 1024 ? `${+(mb / 1024).toFixed(1)} GiB` : `${mb} MiB`
}

function fmtBytes(n: number): string {
  if (!n) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  let v = n
  while (v >= 1000 && i < units.length - 1) { v /= 1000; i++ }
  return `${+v.toFixed(v < 10 ? 1 : 0)} ${units[i]}`
}

function fmtSpeed(mbps?: number): string {
  if (!mbps || mbps > 1_000_000) return '—' // unknown speed is reported as a huge value
  return mbps >= 1000 ? `${+(mbps / 1000).toFixed(1)} Gb/s` : `${mbps} Mb/s`
}

function cpuSummary(m: Machine): string {
  const cpus = m.cpus ?? []
  if (!cpus.length) return '—'
  const cores = cpus.reduce((n, c) => n + (c.cores ?? 0), 0)
  const threads = cpus.reduce((n, c) => n + (c.threads ?? 0), 0)
  const t = threads && threads !== cores ? ` / ${threads} threads` : ''
  const sockets = cpus.length > 1 ? ` · ${cpus.length} sockets` : ''
  return `${cores} cores${t}${sockets}`
}

const showVirtual = ref(false)

function physicalDisks(m: Machine) { return (m.disks ?? []).filter(d => !d.virtual) }
function virtualDisks(m: Machine) { return (m.disks ?? []).filter(d => d.virtual) }

const shownDisks = computed(() =>
  selected.value ? (showVirtual.value ? selected.value.disks ?? [] : physicalDisks(selected.value)) : [],
)

/** Physical disks only: virtual volumes are storage, not hardware. */
function disksSummary(m: Machine): string {
  const disks = physicalDisks(m)
  if (!disks.length) return '—'
  const total = disks.reduce((n, d) => n + d.sizeBytes, 0)
  return `${disks.length} · ${fmtBytes(total)}`
}

function primaryAddress(m: Machine): string {
  // Prefer an IPv4 address; strip the prefix length for the list.
  const addrs = m.addresses ?? []
  const v4 = addrs.find(a => !a.includes(':'))
  return (v4 || addrs[0] || '—').replace(/\/\d+$/, '')
}

function macs(m: Machine): string[] {
  return (m.links ?? []).map(l => l.mac).filter((x): x is string => !!x)
}

const lldpRefreshing = ref(false)

/** Asks Omni CD to read a machine's LLDP neighbors now; the result arrives with the next state update. */
async function refreshLLDP(id: string) {
  lldpRefreshing.value = true
  try {
    await fetch('/api/machines/lldp-refresh', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    })
  } finally {
    // The read itself takes a moment; keep the button busy briefly.
    setTimeout(() => { lldpRefreshing.value = false }, 2000)
  }
}

function lldpText(m: Machine): string {
  const st = m.lldpStatus ?? ''
  if (st === 'ok') {
    const n = (m.lldp ?? []).length
    return n ? `${n} neighbor${n === 1 ? '' : 's'} (see the switch port column below)` : 'Read, but no neighbors seen (a VM usually sees none; on bare metal check that the switch sends LLDP)'
  }
  if (st === 'unavailable') return 'Not reported by this Talos version'
  if (st.startsWith('error')) return 'Could not be read: ' + st.replace(/^error: /, '')
  return m.connected ? 'Needs Talos 1.15 or newer' : 'Not read (machine disconnected)'
}

function platformText(m: Machine): string {
  const parts = [m.platform, m.region, m.zone, m.instanceType].filter(Boolean)
  return parts.join(' · ') || '—'
}

function securityText(m: Machine): string {
  const parts = []
  parts.push(m.secureBoot ? 'Secure Boot' : 'No Secure Boot')
  if (m.bootedWithUki) parts.push('UKI')
  return parts.join(' · ')
}

function labelEntries(m: Machine): [string, string][] {
  return Object.entries(m.labels ?? {}).sort(([a], [b]) => a.localeCompare(b))
}

function fmtDateTime(d?: string): string {
  return d ? new Date(d).toLocaleString() : ''
}

function ago(d?: string): string {
  if (!d) return ''
  const s = Math.floor((Date.now() - new Date(d).getTime()) / 1000)
  if (s < 60) return 'just now'
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}
</script>

<style scoped>
.mc-search {
  background: var(--input-bg); border: 1px solid var(--border-strong); border-radius: 4px; color: var(--text-2);
  font-size: 13px; padding: 6px 12px; outline: none; width: 320px; max-width: 100%;
  font-family: inherit; transition: border-color 0.2s;
}
.mc-search:focus { border-color: var(--accent); }
.mc-filters { display: flex; flex-wrap: wrap; gap: 6px; }
.mc-count { margin-left: 4px; color: var(--text-faint); font-size: 11px; }
.btn-omni.active .mc-count { color: inherit; }
.mc-table-wrap { overflow-x: auto; }
.mc-uuid { font-family: 'SF Mono', 'Fira Code', monospace; font-size: 11px; font-weight: 400; color: var(--text-faint); margin-top: 2px; }
.mc-muted { color: var(--text-faint); }
.mc-small { font-size: 11px; margin-top: 2px; }
.mono { font-family: 'SF Mono', 'Fira Code', monospace; font-size: 12px; }
.mc-wrap { word-break: break-all; }
.mc-link { color: var(--accent); text-decoration: none; }
.mc-link:hover { text-decoration: underline; }
.mc-placeholder-icon { display: flex; justify-content: center; color: var(--text-dim); }
.mc-placeholder-icon :deep(svg) { width: 40px; height: 40px; }
.mc-detail-grid { margin-top: 4px; }
.mc-section { margin-bottom: 12px; }
.mc-dl { display: grid; grid-template-columns: 120px 1fr; gap: 6px 12px; margin: 0; font-size: 13px; }
.mc-dl dt { color: var(--text-faint); }
.mc-dl dd { margin: 0; color: var(--text); min-width: 0; }
.mc-sub-list { margin-top: 10px; font-size: 12px; color: var(--text-2); line-height: 1.7; }
.mc-error { margin-top: 12px; font-size: 12px; color: var(--red); }
.mc-table { width: 100%; border-collapse: collapse; font-size: 13px; margin-top: 12px; }
.mc-table th { text-align: left; color: var(--text-dim); font-weight: 500; font-size: 11px; text-transform: uppercase; letter-spacing: 0.05em; padding: 6px 10px; border-bottom: 1px solid var(--border); white-space: nowrap; }
.mc-table td { padding: 7px 10px; border-bottom: 1px solid var(--border-subtle); color: var(--text-2); vertical-align: top; }
.mc-virtual td { color: var(--text-faint); }
.mc-toggle { margin-top: 10px; background: none; border: none; padding: 0; color: var(--accent); font-size: 12px; cursor: pointer; font-family: inherit; }
.mc-toggle:hover { text-decoration: underline; }
.mc-up { color: var(--green); }
.mc-planned { margin: 4px 0 20px; }
.mc-planned .cluster-labels, .mc-dl .cluster-labels { margin: 0; }
.mc-unnamed { font-weight: 400; color: var(--text-muted); }
.mc-planned-title { font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.08em; color: var(--text-faint); margin-bottom: 4px; }
.mc-planned-sub { font-size: 12px; color: var(--text-faint); margin-bottom: 6px; }
.mc-tag.mc-tag-ok { border-color: var(--green); color: var(--green); }
.mc-tag.mc-tag-busy { border-color: var(--blue); color: var(--blue); }
.mc-tag.mc-tag-warn { border-color: var(--orange); color: var(--orange); }
.mc-rule-conflict { color: var(--red); }
.mc-label-src { margin-left: 6px; font-size: 10px; color: var(--text-faint); }
.mc-small-btn { font-size: 11px; padding: 2px 8px; margin-left: 4px; }
.mc-inv-msg { color: var(--text-muted); max-width: 360px; white-space: normal; line-height: 1.4; }
.mc-actions { display: flex; gap: 8px; margin-top: 14px; }
.mc-patch { margin-top: 14px; }
.mc-patch summary { cursor: pointer; font-size: 12px; color: var(--text-muted); }
.mc-patch pre { margin: 8px 0 0; padding: 12px; background: var(--bg); border: 1px solid var(--border); border-radius: 6px; font-size: 12px; color: var(--text-2); overflow-x: auto; }
.mc-down { color: var(--text-faint); }
.mc-tag { margin-left: 6px; font-size: 10px; padding: 1px 5px; border-radius: 3px; border: 1px solid var(--border-strong); color: var(--text-muted); font-family: inherit; }
@media (max-width: 640px) {
  .mc-dl { grid-template-columns: 1fr; gap: 2px; }
  .mc-dl dd { margin-bottom: 6px; }
}
</style>
