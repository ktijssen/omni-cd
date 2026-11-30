export interface OmniHealth {
  status: string
  lastCheck: string
  downSince?: string
  error?: string
}

export interface GitInfo {
  name?: string
  repo: string
  branch: string
  sha: string
  shortSha: string
  commitMessage: string
  commitAuthor?: string
  lastSync: string
  syncError?: string
}

export interface ReconcileInfo {
  type: string
  status: string
  startedAt: string
  finishedAt: string
}

export interface NodeGroup {
  name?: string
  count: number
  machineClass?: string
  machines?: string[]
  extensions?: string[]
}

export interface ResourceInfo {
  id: string
  type: string
  status: string
  provisionType?: string
  diff?: string
  fileContent?: string
  liveContent?: string
  error?: string
  talosVersion?: string
  kubernetesVersion?: string
  controlPlane?: NodeGroup
  workers?: NodeGroup[]
  clusterReady?: string
  kubernetesApiReady?: string
  controlplaneReady?: string
  clusterPhase?: string
  machinesHealthy?: number
  machinesTotal?: number
  /** User labels on the Omni Cluster resource (omni.sidero.dev/* hidden). */
  labels?: Record<string, string>
  /** Labels declared in the cluster's Git template. */
  templateLabels?: Record<string, string>
  etcdStatus?: string
  wireGuardStatus?: string
  lastBackupTime?: string
  backupEnabled?: boolean
  clusterExtensions?: string[]
  machineExtensions?: Record<string, string[]>
  machineHostnames?: Record<string, string>
  lastSyncResult?: string
  lastSyncError?: string
  lastSyncTime?: string
  lastSyncSHA?: string
  lastSyncAuthor?: string
  lastSyncMessage?: string
  syncStatusSince?: string
  createdAt?: string
  autoSync?: boolean
  repoName?: string
  /** Names of the maintenance windows that include this cluster (computed). */
  maintenanceWindows?: string[]
  /** Combined status of those windows (computed). */
  maintenanceStatus?: MaintenanceStatus
}

export type Weekday = 'mon' | 'tue' | 'wed' | 'thu' | 'fri' | 'sat' | 'sun'

/** One weekly range in server time. End <= start means it ends the next day. */
export interface MaintenanceTimeRange {
  days: Weekday[]
  start: string // "HH:MM"
  end: string // "HH:MM"
}

/** A named window: one weekly time range applied to one or more clusters. */
export interface MaintenanceWindow extends MaintenanceTimeRange {
  id: string
  name: string
  clusters: string[]
  /** Clusters with all of these labels are included too (AND), now and later. */
  selector?: Record<string, string>
}

/** Computed by the server; *Text fields are already in server time, e.g. "Sat 06:00". */
export interface MaintenanceStatus {
  open: boolean
  currentEnd?: string
  nextStart?: string
  currentEndText?: string
  nextStartText?: string
}

export interface MaintenanceWindowView extends MaintenanceWindow {
  status: MaintenanceStatus
  /** Clusters the window applies to right now (by name or label). */
  matchedClusters: string[]
}

export interface LogEntry {
  timestamp: string
  level: string
  label: string
  message: string
}

export interface RepoConfigView {
  name: string
  url: string
  branch: string
  hasToken: boolean
  clustersPath: string
  mcPath: string
  fromConfig: boolean
}

export interface SnapshotData {
  serverStartedAt: string
  appVersion: string
  omniEndpoint: string
  omniVersion: string
  omniHealth: OmniHealth
  omniEnvLocked: boolean
  omniConfigured: boolean
  omniHasStoredKey: boolean
  git: GitInfo
  repos?: GitInfo[]
  repoConfigs?: RepoConfigView[]
  lastReconcile: ReconcileInfo
  machineClasses: ResourceInfo[]
  clusters: ResourceInfo[]
  clustersEnabled: boolean
  repoClusterMap?: Record<string, string[]>
  repoMachineClassMap?: Record<string, string[]>
  maintenanceWindows?: MaintenanceWindowView[]
  /** Zone maintenance window times are read in, e.g. "UTC" or "Europe/Amsterdam". */
  maintenanceTimezone?: string
  /** Machines registered with Omni (live inventory). */
  machines?: Machine[]
  /** Machines planned in Omni CD, matched to registered machines by MAC. */
  inventory?: InventoryEntryView[]
  /** LLDP label rules with the machines they match. */
  labelRules?: LabelRuleView[]
  logs: LogEntry[]
  logLevel: string
}

export interface MachineLink {
  name: string
  mac?: string
  speedMbps?: number
  up: boolean
  description?: string
}

export interface MachineCPU {
  description?: string
  manufacturer?: string
  cores?: number
  threads?: number
  frequencyMHz?: number
}

export interface MachineMemory {
  sizeMB: number
  description?: string
}

export interface MachineDisk {
  path: string
  model?: string
  serial?: string
  wwid?: string
  type?: string
  transport?: string
  sizeBytes: number
  systemDisk?: boolean
  readonly?: boolean
  busPath?: string
  /** Device without hardware behind it (device-mapper, NVMe-oF volume). */
  virtual?: boolean
}

export interface LLDPNeighbor {
  /** The machine's interface the neighbor was seen on. */
  link: string
  chassisId?: string
  systemName?: string
  systemDescription?: string
  portId?: string
  portDescription?: string
}

export interface Machine {
  /** Machine UUID (SMBIOS system UUID). */
  id: string
  hostname?: string
  connected: boolean
  maintenance: boolean
  available: boolean
  installed: boolean
  powerState?: 'on' | 'off'
  lastError?: string
  cluster?: string
  role?: 'controlplane' | 'worker'
  talosVersion?: string
  initialTalosVersion?: string
  schematicId?: string
  extensions?: string[]
  kernelArgs?: string[]
  secureBoot?: boolean
  bootedWithUki?: boolean
  arch?: string
  platform?: string
  region?: string
  zone?: string
  instanceType?: string
  instanceId?: string
  managementAddress?: string
  addresses?: string[]
  defaultGateways?: string[]
  links?: MachineLink[]
  cpus?: MachineCPU[]
  memoryMB?: number
  memoryModules?: MachineMemory[]
  disks?: MachineDisk[]
  labels?: Record<string, string>
  /** Switch ports seen over LLDP (Talos 1.15+). */
  lldp?: LLDPNeighbor[]
  /** Result of the last LLDP read: "ok", "unavailable" or "error: …"; empty when not read. */
  lldpStatus?: string
  createdAt?: string
}

export interface ManifestStatus {
  phase: string
  kind: string
  name: string
  namespace: string
  group: string
}

export interface ManifestGroupStatus {
  phase: string
  mode: string
  manifests: Record<string, ManifestStatus>
}

export interface ClusterManifestStatus {
  groups: Record<string, ManifestGroupStatus>
  outOfSync: number
  total: number
  lastError: string
}

export interface AuditEntry {
  timestamp: string
  user: string
  action: string
  resource: string
  kind: string
}

export interface MeResponse {
  username: string
  role: string
  authDisabled: boolean
  oidcEnabled: boolean
}

export type InventoryState =
  | 'waiting' | 'conflict' | 'unsupported' | 'in-cluster'
  | 'pending' | 'configured' | 'active' | 'error'

export interface InventoryEntry {
  id: string
  /** Optional; shown in Omni CD only. */
  name?: string
  /** Identifies the machine; lower-case colon notation, e.g. aa:bb:cc:dd:ee:ff. Either mac or lldp is set. */
  mac?: string
  /** Identifies the machine by the switch port it is cabled to (Talos 1.15+). */
  lldp?: { switch: string; port: string }
  /** Interface that gets the address, e.g. enp1s0f1; empty = the NIC with mac. */
  interface?: string
  /** Static address with prefix length, e.g. 10.0.12.11/24. */
  address: string
  gateway?: string
  nameservers?: string[]
  /** Labels Omni CD sets on the machine in Omni once it is matched. */
  labels?: Record<string, string>
  /** UUID of the machine the entry was last matched to (set by Omni CD). */
  machineId?: string
}

export interface InventoryEntryView extends InventoryEntry {
  status: { state: InventoryState; machineId?: string; message?: string }
  /** The config patch Omni CD sends to Omni for this entry. */
  patch?: string
}

/** Labels every machine that sees a matching switch (and port) over LLDP. */
export interface LabelRule {
  id: string
  name: string
  /** Matches the switch's system name or chassis ID; "*" matches any text. */
  switch: string
  /** Optionally matches the port ID or description; empty is any port. */
  port?: string
  /** Values may use {switch}, {port} and {1}, {2}, … for the *s. */
  labels: Record<string, string>
}

export interface LabelRuleMachine {
  id: string
  hostname?: string
  cluster?: string
  labels: Record<string, string>
  /** Keys another rule or port gives a different value: not set. */
  conflicts?: string[]
  /** Keys the machine's own inventory entry sets instead. */
  overridden?: string[]
}

export interface LabelRuleView extends LabelRule {
  machines: LabelRuleMachine[]
}
