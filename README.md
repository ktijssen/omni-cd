> [!IMPORTANT]
> This is an independent, community-built project and is **not** an official product of [Sidero Labs](https://www.siderolabs.com/). It is not affiliated with, endorsed by, or supported by Sidero Labs. Omni and Talos Linux are trademarks of Sidero Labs, Inc.

# Omni CD

A GitOps operator for [Sidero Omni](https://www.siderolabs.com/omni/) — continuously reconciles **MachineClasses** and **Clusters** from Git to your Omni instance.

![License](https://img.shields.io/badge/license-MPL--2.0-blue)
![Release](https://img.shields.io/github/v/release/ktijssen/omni-cd)

<details>
<summary>Screenshots</summary>
<br>

| Clusters | Cluster Detail |
|---|---|
| ![Clusters](docs/clusters-grid.png) | ![Cluster Detail](docs/cluster-detail-graph.png) |

| Machine Classes | Repos |
|---|---|
| ![Machine Classes](docs/machine-classes-grid.png) | ![Repos](docs/repos.png) |

</details>

---

## Quick Start

```bash
docker run -d \
  -v omni-cd-data:/data \
  -p 8080:8080 \
  ghcr.io/ktijssen/omni-cd:latest
```

Open `http://localhost:8080` — you will be redirected to `/setup` to create the admin account on first boot. The Omni endpoint and service account key can be configured there, declared in a YAML config file (mount with `--config-path=/config/config.yaml`), or supplied via environment variables. See [`deploy/config.example.yaml`](deploy/config.example.yaml) for the file schema.

This gets the container running, but Omni CD has nothing to sync yet — add at least one Git repository (via the **Repos** page in the UI, or the `repos:` key in the config file) before it will manage any MachineClasses or Clusters. See [Repository management](docs/configuration.md#repository-management) for the expected layout.

→ For Docker Compose and Helm see [Installation](docs/installation.md).

---

## Features

- **GitOps sync** — MachineClasses and Clusters continuously reconciled from Git to Omni
- **Multi-repo** — Manage resources from multiple Git repositories in one instance
- **Drift detection** — Detects out-of-sync resources without applying changes; colour-coded diff view
- **Live cluster status** — Health badges for cluster, controlplane, API, etcd, and WireGuard
- **Kubernetes manifest status** — Per-cluster manifest sync status with group, mode, phase, and per-resource breakdown
- **Machine graph** — Visual DAG: Git → Omni → Cluster → MachineSets → Machines
- **Machine inventory** — Every machine registered with Omni with its UUID, CPU, memory, disks, NICs and MACs, addresses, and status; plan machines by MAC to give them a static IP as soon as they register, and label machines automatically by the switch they are cabled to (LLDP label rules)
- **Per-cluster auto-sync** — Enable or disable automatic sync per cluster from the UI
- **Maintenance windows** — Limit automatic syncs of a group of clusters to weekly time windows (e.g. Tue/Thu 22:00–02:00)
- **Unmanaged clusters** — Export externally-created clusters as YAML templates
- **Authentication** — Local login and OIDC/SSO; configurable roles, session management
- **Audit log** — Every user action recorded with actor, action, and resource; 30-day retention
- **Real-time UI** — WebSocket-driven dashboard; no page refreshes needed
- **Light and dark mode** — Follows the OS setting, or pick one in the top bar
- **Persistent state** — State and logs survive container restarts via volume mount
- **Prometheus metrics** — `/metrics` endpoint with cluster, MC, reconcile, and Omni health metrics; includes Grafana dashboard and ServiceMonitor
- **Helm chart** — Ingress, HTTPRoute (Gateway API), existing secrets, and Prometheus ServiceMonitor support

---

## Compatibility

|                | Omni 1.8 | Omni 1.9 | Omni 1.10 | Omni 1.11 | Omni 1.12 | Omni 1.13 | Omni 1.14+ |
| -------------- | -------- | -------- | --------- | --------- | --------- | --------- | ---------- |
| Omni CD v0.5.x | ✓        | ✓        | ✓         |           |           |           |            |
| Omni CD v0.6.x |          | ✓        | ✓         | ✓         | ✓         | ✓         |            |
| Omni CD v0.7.x |          |          |           |           | ✓         | ✓         | ✓          |

---

## Documentation

| | |
|---|---|
| [Installation](docs/installation.md) | Docker, Docker Compose, Helm, data layout |
| [Configuration](docs/configuration.md) | Environment variables, repository structure |
| [Authentication](docs/authentication.md) | Local login, OIDC/SSO, user roles |
| [Web UI](docs/web-ui.md) | Page-by-page reference with screenshots |
| [API Reference](docs/api.md) | All endpoints with roles and payloads |
| [Development](docs/development.md) | Task commands, troubleshooting, contributing |

---

## License

[Mozilla Public License 2.0](LICENSE)

---

## Contributing

Contributions are welcome. Please open an issue or submit a pull request on [GitHub](https://github.com/ktijssen/omni-cd).

---

## Feedback

Have a question, idea, or found a bug? I'd love to hear from you. You can find me in the **Sidero Labs Community Slack** — feel free to reach out there.

→ [Join the Sidero Labs Community Slack](https://inviter.co/sidero-labs-community)
