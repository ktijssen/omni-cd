# Web UI

The UI is a single-page app with a collapsible sidebar. Navigating to `/` redirects to `/clusters`.

---

**Light and dark mode** — the toggle in the top bar switches between Light, Dark and System (follows the operating system's setting, the default). The choice is remembered per browser.

## Clusters (`/clusters`)

![Clusters grid view](clusters-grid.png)

Card grid showing one card per cluster with:
- The cluster's labels from Omni (e.g. those set with `labels:` in the cluster template); Omni's own `omni.sidero.dev/*` labels are hidden
- Talos and Kubernetes versions
- Cluster, controlplane, API, etcd, and WireGuard health badges
- Controlplane and worker pool configuration
- Per-cluster **Refresh**, **Sync**, **Auto-Sync** toggle, and **Delete** actions

The toolbar supports:
- **Status** — filter by sync status or cluster health
- **Sort** — by name or last sync time
- **Show** — page size (5, 10, 15, 20, or All)
- **Grid / List** layout toggle

![Clusters list view](clusters-list.png)

Click a cluster card to open the detail page.

### Cluster Detail

![Cluster detail graph](cluster-detail-graph.png)

Four tabs:

| Tab | Contents |
|---|---|
| **Graph** | Visual DAG: Git → Omni → Cluster → MachineSets → Machines |
| **Live** | Current resource YAML as seen by Omni, with collapsible fold sections at every indentation level |
| **Diff** | Colour-coded diff between desired (Git) and live state |
| **Manifests** | Kubernetes manifest sync status from Omni — grouped by manifest group, showing mode (Full / One-Time), overall phase, and a per-resource table of Kind, Name, Namespace, and sync status |

The **Manifests** tab appears only when manifest data is available for the cluster. Manifest groups are collapsed by default; click a group row to expand it.

Clusters created outside of Git (unmanaged) show an **Export** button to download them as a YAML template.

---

## Machine Classes (`/machineclasses`)

![Machine Classes grid view](machine-classes-grid.png)

Card grid showing each MachineClass with its provisioning mode, resource settings, machine limit, and a live **Used by** list of clusters referencing it.

Each card has **Refresh**, **Sync**, **Auto-Sync** toggle, and **Delete** actions. Click a cluster chip to jump directly to that cluster.

![Machine Classes list view](machine-classes-list.png)

The toolbar supports the same Status, Sort, Show, and layout controls as the Clusters view.

---

## Machines (`/machines`)

Live inventory of every machine registered with Omni, including machines that are not (yet) in a cluster. The list shows hostname and UUID, status, cluster and role, CPU, memory, physical disks, primary IP and MAC, and Talos version. Filter by **Available**, **In cluster**, or **Disconnected**, and search on hostname, UUID, MAC, IP, disk serial, CPU model, or `key=value` label.

Click a machine for its details:

- **Overview** — UUID, hostname, cluster and role, Talos version (and the version it registered with), whether Talos is installed, architecture, platform (region, zone, instance type in clouds), power state, Secure Boot/UKI, and when it registered.
- **Hardware** — CPU model, cores, threads, and clock speed; total memory and modules.
- **Network** — addresses, default gateways, the Omni (SideroLink) address, and every physical interface with MAC, link state, speed, NIC model, and the switch port it is cabled to (LLDP, Talos 1.15+).
- **Disks** — physical disks with size, type, model, serial, and WWID. Virtual volumes (device-mapper, NVMe-oF), for example from in-cluster storage, are hidden behind a toggle.
- **Labels & Image** — user labels, schematic ID, extensions, and kernel args (join tokens are redacted).

The machine list is read live from Omni.

### Static IPs for new machines

Admins can plan a machine before it is connected: **Add Machine** identifies the machine either by a **MAC address** or by the **switch port** it is cabled to (LLDP: the switch's system name or chassis ID, and the port ID or description, as the switch announces them). It also takes optionally the interface that gets the IP (e.g. `enp1s0f1`; by default the NIC with that MAC, or the NIC cabled to that switch port), an optional **hostname**, the static address with prefix length (e.g. `10.0.12.11/24`), and optionally a gateway, DNS servers, and **labels**.

For a machine that already registered, **Set Static IP** on its detail page lets you pick one of its interfaces and pre-fills its current address and gateway.

When a machine with that MAC registers with Omni (usually booting with DHCP), Omni CD creates a machine-level config patch (`400-omni-cd-network-<machine UUID>`, label `omni-cd/inventory-entry`). Omni applies machine patches to machines in maintenance mode right away, so the machine moves to its static address **before** it joins a cluster, and keeps it once it does. The patch uses Talos' multi-document network config for the machine's interface with that MAC (its name is looked up when the machine registers, so the patch is shown once it has):

```yaml
apiVersion: v1alpha1
kind: LinkConfig
name: enp1s0f0
addresses:
  - address: 10.0.12.11/24
routes:
  - gateway: 10.0.12.1
```

A machine with a static IP gets a **static** tag in the Network column (with its status while it is not active yet), and a **Static network** card on its detail page with the status and the patch. Static IPs whose MAC no registered machine has yet are listed under **Waiting for registration** above the machine list. Statuses: *Waiting for machine*, *Pending*, *Patch applied*, *Active* (the machine reports the address), or a problem. Safety rules:

- A machine that is already in a cluster is never changed: its patch is not created, updated or removed (*In cluster — not applied*).
- Nothing is applied when a MAC is reported by several machines, or one machine matches several entries (*Conflict*).
- With a hostname, the patch also holds a `HostnameConfig` (`auto: off`, `hostname: <name>`), so the machine gets that hostname together with the static IP, before it joins a cluster. `auto: off` replaces the `auto: stable` that Talos generates for cluster configs (the two cannot be combined with a hostname). Hostnames are lower-cased and may only contain letters, digits, `-` and `.`.
- **Labels** (`key = value`) are set on the machine in Omni (its MachineLabels, as with labels set in the Omni UI) as soon as it is matched, so machine classes can select it. Unlike the network patch they are also set on machines that are already in a cluster, as they do not change the machine's config — but a machine class selecting on them may pick the machine up. Omni CD only changes the label keys it set itself (recorded in the `omni-cd/managed-labels` annotation): labels from the Omni UI or platform tags are left alone, a label removed from the entry is removed from the machine, and removing the entry removes all its labels. It works the other way too: when someone removes one of these labels from the machine in Omni, it is removed from the entry as well (logged, and in the audit log as `machine-label-delete` by `omni-cd`) instead of being set again. A label whose value is changed in Omni is set back to the entry's value. `omni.sidero.dev/` labels are not allowed.
- Machines need Talos 1.12 or newer (*Talos too old* otherwise). Matching by switch port needs Talos 1.15 or newer, which reports LLDP neighbors; Omni CD reads them through Omni's Talos API proxy (also for machines in maintenance mode) when a machine connects, reboots, changes Talos version or a link goes up or down, retrying a few times over the next minutes while no neighbors are seen yet, and otherwise every 30 minutes. **Refresh LLDP** on the machine's page reads them right away, e.g. after moving a cable on a running machine.
- Once a static IP is bound to a machine, its patch is kept while that machine exists, even if the match is temporarily lost (e.g. LLDP not read yet after a restart).
- Removing a planned machine removes its patch, and the machine falls back to its default network configuration (usually DHCP), unless it is in a cluster.
- When a machine is deleted from Omni, its planned entry is deleted too (recorded in the audit log as `machine-delete` by `omni-cd`). Entries that never matched a machine stay until you remove them. A replacement machine with the same MAC takes over the entry.
- Omni CD only updates or deletes patches it created; changes made to them in Omni are overwritten within a minute.

Make sure the address and gateway are right: a machine with a wrong static network loses its connection to Omni.

### Label rules

**Add Label Rule** labels machines by the switch they are cabled to, without an entry per machine: every machine that sees a matching switch over LLDP (Talos 1.15 or newer) gets the rule's labels in Omni, including machines that register later. A rule has a name, a **switch** pattern (matched against the switch's system name or chassis ID, not case-sensitive), an optional **port** pattern (port ID or description), and one or more labels. `*` matches any text.

Label values can take parts of the switch port: `{switch}` (the switch name), `{port}` (the port ID), and `{1}`, `{2}`, … for what each `*` matched, switch pattern first, then port pattern. Characters a label value cannot hold become `-` (port `Gi1/0/12` gives `Gi1-0-12`). Examples:

| Switch | Port | Labels | Machine on `ams-r01-tor1` port `Ethernet12` gets |
|---|---|---|---|
| `ams-*` | | `site = ams`, `region = eu-west` | `site=ams`, `region=eu-west` |
| `*-*-tor*` | | `site = {1}`, `rack = {2}` | `site=ams`, `rack=r01` |
| `*` | | `switch = {switch}`, `port = {port}` | `switch=ams-r01-tor1`, `port=Ethernet12` |

The dialog previews which machines match and the labels they get. Rules are listed under **Label rules** on the Machines page with the number of machines they match; a machine's **Labels** show which rule (or static IP entry) set each label.

- A machine's own static IP entry wins over rules for the same label key.
- When matching rules give one machine different values for the same key (e.g. `switch = {switch}` on a machine cabled to two switches), that key is not set and the rule shows a conflict.
- Rule labels are set on machines in a cluster too. They do not change the machine's config, but a machine class selecting on them may pick a machine up.
- The rule is the source of truth: a rule label removed or changed in Omni is set again within a minute. Remove or change the rule instead.
- A label is removed when its rule is removed or changed, or when the machine's LLDP shows it is no longer on a matching switch. While LLDP cannot be read (just after a restart, machine disconnected, read errors) the labels stay. Omni CD records which keys come from rules in the `omni-cd/rule-labels` annotation.
- Changes are recorded in the audit log as `label-rule-create`, `label-rule-update` and `label-rule-delete`.

---

## Instances (`/instances`)

![Instances](instances.png)

Manage the Omni endpoint and service account key. When credentials are provided via environment variables they are shown as read-only. When not set via ENV, use **Add Omni Instance** to configure the connection, or **Edit** / **Delete** an existing one. Changes take effect immediately.

---

## Repos (`/repos`)

![Repos view](repos.png)

Add, edit, and remove Git repositories at runtime without restarting. Supports optional per-repo authentication tokens. Default paths are `clusters/` and `machine-classes/` if not specified.

---

## Maintenance Windows (`/maintenance-windows`)

Found under **Settings → Maintenance Windows**. A maintenance window restricts when Omni CD may change clusters automatically. It has a name, one weekly time range (for example *Tue and Thu 22:00–02:00*), and the clusters it applies to.

Click **Add Maintenance Window**, enter a name, choose the clusters, pick the days and the start and end time (24-hour). Clusters can be chosen two ways, and combined:

- **Select by label** — e.g. `env = production`. The window applies to every cluster with all of these labels, including clusters created or labelled later. Labels from Omni and from the `labels:` in the cluster template in Git both count, so a new cluster waits for the window even before it exists in Omni. The dialog previews which clusters match.
- **Tick clusters** individually. Clusters already matched by a label are shown ticked with *via label*.

Each window is shown as a card with its time range, its labels, the clusters it currently applies to, and an **Open** / **Closed** badge, and can be edited or removed there. The cluster detail page also shows the status, but windows are managed only from this page.

Times are in the server's timezone, shown at the top of the page. It is UTC unless the `TZ` environment variable is set on the container (e.g. `TZ=Europe/Amsterdam`). For different hours on different days, create several windows; a cluster can be in more than one and may be synced when any of them is open.

While auto-sync is on and the window is closed:

- Changes from Git are detected and shown as **Out of Sync**, but not applied.
- A cluster that is in Git but not yet in Omni stays **Missing** and is not created.
- A cluster removed from Git is not deleted.

When the window opens, Omni CD applies the pending changes within about 30 seconds, without waiting for a new commit. The manual **Sync** button, deleting a cluster from the UI, and removing a repository all ignore the window. If auto-sync is off, nothing is applied automatically whether or not the window is open.

Creating, editing and removing a window is recorded in the audit log (`maintenance-window-create`, `-update`, `-delete`).

---

## Users (`/users`)

![Users — local account](users-local.png)

### Local Admin Account

- **Edit Profile** — update the display name
- **Change Password** — change your password (requires current password; enforces strength rules)

### SSO Users

When OIDC or Auth0 is enabled, all users who have logged in via SSO are listed here with their assigned role. Admins can change each user's role (`admin`, `viewer`, or `none`) or remove them.

![Users — SSO users list](users-sso.png)

![Users — edit SSO user role](users-sso-edit.png)

> This page is hidden and inaccessible when `AUTH_DISABLED=true`.

---

## Logs (`/logs`)

![Logs](logs.png)

Reconciler log stream with filtering and export:

- **Level** — filter by ALL / DEBUG / INFO / WARN / ERROR
- **Component** — narrow to a specific component
- **Search** — filter by message content
- **Order** — oldest first (default) or newest first
- **Download Today's Logs** — download the current day's `.jsonlog` file
- **Show Logs** — browse all stored daily log files with individual download buttons

Logs are written to daily rotating `.jsonlog` files under `/data/logs/` and re-loaded on restart. Files older than `LOG_RETENTION_DAYS` days are deleted automatically.

---

## Audit Log (`/audit`)

![Audit log](audit.png)

Records every user-initiated action:

| Column | Description |
|---|---|
| Time | UTC timestamp |
| User | Username or email of the actor |
| Action | What was done (e.g. `login`, `sync`, `delete`, `repo-add`) |
| Resource | The affected resource name |
| Kind | Resource type (`cluster`, `machineclass`, `repo`, `user`, `session`) |

Filters: **Kind**, **Action**, and free-text **Search**. Download options identical to the Logs page.

Audit files are stored under `/data/audit/` and kept for `AUDIT_RETENTION_DAYS` days (default: 30).
