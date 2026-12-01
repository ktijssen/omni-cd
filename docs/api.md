# API Reference

All endpoints require an active session cookie unless `AUTH_DISABLED=true`. Viewer-role sessions have read-only access; admin-role sessions can perform mutations.

---

## State & Reconciliation

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/ws` | viewer | WebSocket — real-time state updates |
| `GET` | `/api/state` | viewer | Current application state as JSON |
| `POST` | `/api/reconcile` | admin | Trigger a full sync (apply + delete) |
| `POST` | `/api/check` | admin | Git refresh only — no changes applied |
| `POST` | `/api/clusters-toggle` | admin | Toggle global cluster auto-sync on/off |

## Clusters

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/refresh-cluster` | admin | Drift-check a single cluster `{"id":"name"}` |
| `POST` | `/api/force-cluster` | admin | Force sync a single cluster `{"id":"name"}` |
| `POST` | `/api/delete-cluster` | admin | Delete a cluster `{"id":"name"}` |
| `POST` | `/api/set-cluster-autosync` | admin | Set per-cluster auto-sync `{"id":"name","autoSync":true}` |
| `POST` | `/api/export-cluster` | admin | Export an unmanaged cluster as YAML `{"id":"name"}` |

## Machine Classes

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/refresh-mc` | admin | Drift-check all machine classes |
| `POST` | `/api/refresh-single-mc` | admin | Drift-check a single machine class `{"id":"name"}` |
| `POST` | `/api/sync-machineclass` | admin | Force sync a single machine class `{"id":"name"}` |
| `POST` | `/api/delete-machineclass` | admin | Delete a machine class `{"id":"name"}` |
| `POST` | `/api/set-mc-autosync` | admin | Set per-machine-class auto-sync `{"id":"name","autoSync":true}` |

## Repositories

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/repos` | admin | Add a git repository |
| `PUT` | `/api/repos` | admin | Update a git repository |
| `DELETE` | `/api/repos` | admin | Remove a git repository |
| `POST` | `/api/repos/test` | admin | Test Git repo connectivity `{"url":"…","branch":"…","token":"…"}` |

## Omni Instance

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/omni-instance` | admin | Get current Omni instance config |
| `POST` | `/api/omni-instance` | admin | Save Omni instance config |
| `POST` | `/api/omni-instance/test` | admin | Test Omni connection |
| `POST` | `/api/omni-instance/refresh` | admin | Re-check connectivity and refresh version |
| `DELETE` | `/api/omni-instance` | admin | Remove stored Omni instance config |

## Logs

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/logs/files` | viewer | List available daily log files |
| `GET` | `/api/logs/download?date=YYYY-MM-DD` | viewer | Download a specific day's log file |

## Audit Log

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/audit` | viewer | List audit log entries (newest first) |
| `GET` | `/api/audit/files` | viewer | List available daily audit files |
| `GET` | `/api/audit/download?date=YYYY-MM-DD` | viewer | Download a specific day's audit file |

## Users

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/users` | admin | List local users (username + display name) |
| `POST` | `/api/users/change-password` | admin | Change password `{"currentPassword":"…","newPassword":"…"}` |
| `POST` | `/api/users/update-profile` | admin | Update display name `{"newDisplayName":"…"}` |
| `GET` | `/api/users/oidc` | admin | List SSO users with roles |
| `PATCH` | `/api/users/oidc` | admin | Update an SSO user's role `{"email":"…","role":"admin\|viewer\|none"}` |
| `DELETE` | `/api/users/oidc` | admin | Remove an SSO user `{"email":"…"}` |

## OIDC Config

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/oidc-config` | admin | Get current OIDC configuration (client secret masked) |

## Webhooks

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/webhook` | public | Trigger a git refresh via incoming webhook (GitHub format, validated with `WEBHOOK_SECRET` if set) |

## Session

| Method | Path | Role | Description |
|---|---|---|---|
| `GET` | `/api/me` | viewer | Current user's username, role, and auth configuration |

## Authentication

| Method | Path | Description |
|---|---|---|
| `POST` | `/login` | Local username/password login (form fields `username`, `password`) |
| `POST` | `/logout` | Invalidate current session (`GET` returns `405`) |
| `GET` | `/auth/login` | Initiate OIDC login flow |
| `GET` | `/auth/callback` | OIDC callback |
| `GET` | `/healthz` | Health check for liveness and readiness probes. Returns `200 ok` while the web server is serving; does not check Omni or Git. No authentication |

Cross-site `POST`, `PUT`, `PATCH` and `DELETE` requests from a browser (marked by `Sec-Fetch-Site: cross-site`, or an `Origin` that does not match the `Host`) are rejected with `403` on every endpoint, including `/login`. Requests without these headers, such as from `curl` or webhooks, are not affected.

## Maintenance Windows

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/maintenance-windows` | admin | Create a window (body below, without `id`); returns the window with its new `id` |
| `PUT` | `/api/maintenance-windows` | admin | Replace the window with the given `id` |
| `DELETE` | `/api/maintenance-windows` | admin | Delete a window `{"id":"…"}` |

Windows and their current status are part of the state snapshot (`maintenanceWindows`, plus `maintenanceTimezone`).

```json
{
  "id": "3f9c2a1b7d4e8f60",
  "name": "Weekend production",
  "clusters": ["staging"],
  "selector": { "env": "production" },
  "days": ["tue", "thu"],
  "start": "22:00",
  "end": "02:00"
}
```

- Times are in the **server's timezone**: the `TZ` environment variable, UTC when unset. With `TZ=Europe/Amsterdam` windows follow daylight-saving changes.
- Each window has one time range. `days` are `mon`–`sun` and name the day the window **starts**. When `end` is not after `start` the window ends the next day: Tuesday 22:00–02:00 runs until Wednesday 02:00. `start` is inclusive, `end` exclusive.
- The window applies to the clusters listed in `clusters` **plus** every cluster that has all labels in `selector` (`key: value`, AND). A selector also matches clusters created or labelled later. Labels are matched against the live Omni labels and the `labels:` in the cluster's Git template, so a cluster that is only in Git still matches. At least one of `clusters` or `selector` is required; `omni.sidero.dev/*` keys are not allowed.
- In the state snapshot each window has `matchedClusters`: the clusters it applies to right now.
- `name` must be unique (case-insensitive). Every cluster must be known to Omni CD; on `PUT`, clusters already in the window are kept even if they have since disappeared.
- A cluster may be in several windows; it can be synced automatically when any of them is open (overlapping or back-to-back windows count as one).
- Errors return `{"error": "..."}` with `400`, or `404` for an unknown `id`.

## Machine Inventory

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/inventory` | admin | Plan a machine (body below, without `id`); returns it with its new `id` |
| `PUT` | `/api/inventory` | admin | Replace the planned machine with the given `id` |
| `DELETE` | `/api/inventory` | admin | Remove a planned machine `{"id":"…"}` |
| `POST` | `/api/machines/lldp-refresh` | admin | Read a machine's LLDP neighbors now `{"id":"<machine UUID>"}`, or every machine's with an empty body; returns `202`, the result arrives in the state snapshot |

Registered machines are in the state snapshot as `machines`; static IP assignments as `inventory`, each with its `status` (`state`, `machineId`, `message`) and the generated config `patch`.

```json
{
  "id": "9b1d4c2e7a0f3e51",
  "name": "node-a1",
  "mac": "aa:bb:cc:dd:ee:ff",
  "interface": "enp1s0f1",
  "address": "10.0.12.11/24",
  "gateway": "10.0.12.1",
  "nameservers": ["1.1.1.1"]
}
```

- `name` is optional; when set it becomes the machine's hostname (a `HostnameConfig` in the patch). It is lower-cased and must be a valid hostname (letters, digits, `-`, `.`). `mac` accepts colon, dash or dot notation and is stored as `aa:bb:cc:dd:ee:ff`. The MAC, the IP address and a given name must be unique across static IP assignments.
- `address` needs a prefix length. `gateway` (optional) must be inside the subnet; `nameservers` (optional) holds up to 4 IPs.
- The machine is identified by **either** `mac` **or** `lldp`: `{"switch": "leaf-01", "port": "Ethernet12"}` matches a machine whose link sees that switch (system name, case-insensitive, or chassis ID) and port (port ID or description) over LLDP (Talos 1.15+). A MAC or switch port can have only one static IP.
- `interface` (optional, a Linux interface name) is the NIC that gets the address; without it, the NIC with `mac` (or the NIC on which the LLDP switch port was seen) gets it. If the machine has no such interface, nothing is applied and the status is `error`.
- Registered machines carry their LLDP neighbors in the snapshot as `machines[].lldp` (`link`, `systemName`, `chassisId`, `portId`, `portDescription`, `systemDescription`).
- `labels` (optional, up to 16, Kubernetes label syntax, no `omni.sidero.dev/` keys) are set on the matched machine in Omni; only keys Omni CD set are ever changed or removed. A label removed from the machine in Omni is removed from the entry as well. `appliedLabels` (set by Omni CD, ignored in requests) records which labels were confirmed on the machine, so a removal in Omni can be told apart from a label that was not set yet.
- `machineId` is set by Omni CD to the machine the entry matched; it is ignored in requests. When that machine is deleted from Omni (and no other machine has the MAC), the entry is deleted.
- `state` is one of `waiting` (no machine with this MAC yet), `pending`, `configured` (patch in Omni), `active` (the machine reports the address), `in-cluster` (machine already in a cluster: never changed), `unsupported` (Talos before 1.12), `conflict` (MAC on several machines, or a machine matched by several entries), or `error`.
- Errors return `{"error": "..."}` with `400`, or `404` for an unknown `id`.

### Label rules

| Method | Path | Role | Description |
|---|---|---|---|
| `POST` | `/api/inventory/label-rules` | admin | Create a label rule (body below, without `id`); returns it with its new `id` |
| `PUT` | `/api/inventory/label-rules` | admin | Replace the rule with the given `id` |
| `DELETE` | `/api/inventory/label-rules` | admin | Remove a rule `{"id":"…"}` |

```json
{
  "id": "4f0c9a7e21b3d856",
  "name": "Racks",
  "switch": "*-*-tor*",
  "port": "",
  "labels": { "site": "{1}", "rack": "{2}" }
}
```

- Every machine whose LLDP neighbors (Talos 1.15+) match `switch` (system name, case-insensitive, or chassis ID) and, when set, `port` (port ID or description) gets `labels` in Omni. `*` matches any text.
- Label values may use `{switch}`, `{port}`, and `{1}`, `{2}`, … for what each `*` matched (switch pattern, then port pattern); rendered values are cleaned into valid label values. Keys follow the same rules as entry labels; `name` is required and unique.
- An inventory entry's label wins over a rule's for the same key; keys that matching rules give different values are not set.
- The state snapshot lists rules as `labelRules`, each with `machines` (`id`, `hostname`, `cluster`, `labels`, `conflicts`, `overridden`).
- Errors return `{"error": "..."}` with `400`, or `404` for an unknown `id`.
