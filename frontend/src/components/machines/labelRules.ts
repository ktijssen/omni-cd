/**
 * Label rule matching, the same as the server's (internal/inventory/rules.go),
 * for the live preview while a rule is edited.
 */
import type { LLDPNeighbor, Machine } from '@/types'

/** Matches s against a pattern where "*" is any text; returns what each "*" matched. */
export function globMatch(pattern: string, s: string): string[] | null {
  const re = new RegExp('^' + pattern.split('*').map(p => p.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('(.*?)') + '$', 'is')
  const m = re.exec(s)
  return m ? m.slice(1) : null
}

function captures(sw: string, port: string, n: LLDPNeighbor): string[] | null {
  let caps: string[] | null = null
  for (const name of [n.systemName, n.chassisId]) {
    if (name && (caps = globMatch(sw, name))) break
  }
  if (!caps) return null
  if (!port) return caps
  for (const p of [n.portId, n.portDescription]) {
    const pc = p ? globMatch(port, p) : null
    if (pc) return [...caps, ...pc]
  }
  return null
}

/** Makes s a valid label value, as the server does. */
export function cleanLabelValue(s: string): string {
  return s.replace(/[^A-Za-z0-9._-]/g, '-').slice(0, 63).replace(/^[^A-Za-z0-9]+|[^A-Za-z0-9]+$/g, '')
}

function render(labels: Record<string, string>, n: LLDPNeighbor, caps: string[]): Record<string, string> {
  const out: Record<string, string> = {}
  const sw = n.systemName || n.chassisId || ''
  for (const [k, v] of Object.entries(labels)) {
    if (!v.includes('{')) { out[k] = v; continue }
    const val = cleanLabelValue(v.replace(/\{([^{}]*)\}/g, (_, name: string) => {
      if (name === 'switch') return sw
      if (name === 'port') return n.portId ?? ''
      const i = Number(name)
      return Number.isInteger(i) && i >= 1 && i <= caps.length ? caps[i - 1]! : ''
    }))
    if (val) out[k] = val
  }
  return out
}

export interface RulePreview {
  machine: Machine
  labels: Record<string, string>
  /** Keys this rule gives different values through different switch ports. */
  conflicts: string[]
}

/** The machines one rule matches, with the labels it gives each. */
export function previewRule(sw: string, port: string, labels: Record<string, string>, machines: Machine[]): RulePreview[] {
  if (!sw) return []
  const out: RulePreview[] = []
  for (const m of machines) {
    const values: Record<string, Set<string>> = {}
    let matched = false
    for (const n of m.lldp ?? []) {
      const caps = captures(sw, port, n)
      if (!caps) continue
      matched = true
      for (const [k, v] of Object.entries(render(labels, n, caps))) (values[k] ??= new Set()).add(v)
    }
    if (!matched) continue
    const got: Record<string, string> = {}
    const conflicts: string[] = []
    for (const [k, vs] of Object.entries(values)) {
      if (vs.size > 1) conflicts.push(k)
      else got[k] = [...vs][0]!
    }
    out.push({ machine: m, labels: got, conflicts: conflicts.sort() })
  }
  return out.sort((a, b) => (a.machine.hostname || a.machine.id).localeCompare(b.machine.hostname || b.machine.id))
}
