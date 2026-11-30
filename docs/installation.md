# Installation

## Prerequisites

### Omni Service Account

Omni CD requires a service account with at least the **Operator** role to manage MachineClasses and Clusters.

1. In your Omni instance, go to **Settings → Service Accounts**
2. Create a new service account and assign it the **Operator** role (or higher)
3. Copy the generated key — you will need it during setup

> The **Operator** role is the minimum required. The **Admin** role is also supported but grants broader access than necessary.

---

## Docker

```bash
docker run -d \
  -v omni-cd-data:/data \
  -v $(pwd)/config.yaml:/config/config.yaml:ro \
  -p 8080:8080 \
  ghcr.io/ktijssen/omni-cd:latest \
  --config-path=/config/config.yaml
```

`config.yaml` is a YAML file with the schema described in [Configuration](configuration.md). A starter example is at [`deploy/config.example.yaml`](../deploy/config.example.yaml).

If you skip `--config-path`, the binary still starts — you'll be redirected to `/setup` on first boot to create the admin account, and you can configure Omni from the **Instances** page in the web UI. Environment variables also work as an override layer; see [Configuration](configuration.md).

---

## Docker Compose

The compose stack mounts a local `config.yaml` into the container.

```bash
cp deploy/config.example.yaml deploy/compose/config.yaml
# Edit deploy/compose/config.yaml with your values
cd deploy/compose && docker compose up -d
```

`deploy/compose/config.yaml` is gitignored. The compose file passes `--config-path=/config/config.yaml` and publishes the `webPort` from the config. The metrics port is not published (see [Prometheus Metrics](#prometheus-metrics)). See [`deploy/compose/docker-compose.yaml`](../deploy/compose/docker-compose.yaml).

---

## Helm

```bash
helm install omni-cd oci://ghcr.io/ktijssen/charts/omni-cd \
  --namespace omni-cd \
  --create-namespace \
  --set config.omni.endpoint=https://your-omni-instance.example.com \
  --set config.omni.serviceAccountKey=your-service-account-key
```

The chart renders a Kubernetes Secret containing a single `config.yaml` key and mounts it at `/config/config.yaml`. See [`deploy/helm/omni-cd/README.md`](../deploy/helm/omni-cd/README.md) for the full chart documentation including `existingSecret`, layered `additionalConfigSources` (e.g. for ExternalSecret-managed credentials), Ingress / HTTPRoute, and Prometheus ServiceMonitor support.

---

## Prometheus Metrics

The application exposes a Prometheus-compatible `/metrics` endpoint on a dedicated port (default `9090`). It has **no authentication** and reveals the Omni URL, cluster names, and versions, so by default it only listens on `127.0.0.1`, like Omni's own metrics endpoint since v1.13. Open it up with `metricsBindAddress` (`METRICS_BIND_ADDRESS`), and make sure only Prometheus can reach the port.

> **Upgrading:** `/metrics` used to listen on all interfaces. If you scrape it from another host or through a published Docker port, set `METRICS_BIND_ADDRESS=0.0.0.0`. The Helm chart does this for you when `metrics.enabled` is true.

### Docker

Bind to all interfaces inside the container, and publish the port on the host's loopback (or an internal interface) only:

```bash
docker run -d \
  -v omni-cd-data:/data \
  -e METRICS_BIND_ADDRESS=0.0.0.0 \
  -p 8080:8080 \
  -p 127.0.0.1:9090:9090 \
  ghcr.io/ktijssen/omni-cd:latest
```

### Helm

`metrics.enabled: true` binds `/metrics` to all interfaces in the pod and creates a separate ClusterIP Service, `<release>-omni-cd-metrics`, so exposing the UI Service never exposes metrics. With `metrics.enabled: false`, `/metrics` only listens on `127.0.0.1` inside the pod. Restrict access with a NetworkPolicy if other workloads share the cluster.

Enable a ServiceMonitor for Prometheus Operator:

```yaml
metrics:
  enabled: true
  port: 9090
  serviceMonitor:
    enabled: true
    interval: "30s"
    labels:
      release: prometheus   # match your Prometheus Operator selector
```

Enable the Grafana dashboard ConfigMap (requires the Grafana sidecar):

```yaml
metrics:
  grafanaDashboard:
    enabled: true
    labels:
      grafana_dashboard: "1"
```

Alternatively, import `deploy/grafana/omni-cd-dashboard.json` directly into Grafana.

### Exposed metrics

| Metric | Type | Description |
|---|---|---|
| `omni_cd_clusters_total` | Gauge | Cluster count by `status` label |
| `omni_cd_cluster_machines_healthy` | Gauge | Healthy machines per cluster |
| `omni_cd_cluster_machines_total` | Gauge | Total machines per cluster |
| `omni_cd_machine_classes_total` | Gauge | Machine class count by `status` label |
| `omni_cd_reconcile_last_duration_seconds` | Gauge | Duration of last completed reconcile |
| `omni_cd_reconcile_total` | Counter | Reconcile count by `result` (success/failed) |
| `omni_cd_omni_connected` | Gauge | `1` if Omni is reachable, `0` if not |
| `omni_cd_repos_total` | Gauge | Git repo count by `status` (ok/error) |
| `omni_cd_info` | Gauge | Always `1`; carries `version` label |

---

## Data Layout

All persistent data is stored under `/data`. Mount this as a volume to preserve state across restarts.

| Path | Contents |
|---|---|
| `/data/omni-cd.db` | SQLite database: application state, UI-managed repos, Omni connection, local users, SSO user roles, sessions |
| `/data/omni-cd.db-wal`, `/data/omni-cd.db-shm` | SQLite write-ahead log files — part of the database, keep them with `omni-cd.db` |
| `/data/logs/` | Daily log files (`omni-cd-YYYY-MM-DD.jsonlog`) |
| `/data/audit/` | Daily audit files (`audit-YYYY-MM-DD.jsonlog`) |

> Ensure `/data` is backed by a persistent volume. Without it, all state is lost on container restart.

### Upgrading from JSON storage

Versions before the SQLite store kept their data in JSON files (`state/state.json`, `auth/users.json`, `auth/sessions.json`, `config/repos.json`, `config/instances.json`, `config/oidc-users.json`). On the first start of a newer version these are imported into `omni-cd.db` automatically and renamed to `*.migrated`. The renamed files are kept so you can roll back by renaming them back and starting the older image (changes made after the upgrade are not carried back). When you upgrade again, JSON files the older version wrote after the last import are imported again, so changes made while rolled back are kept; anything changed in the database in the meantime is overwritten by those files.

If the users, SSO users, repos or Omni instance file cannot be parsed, startup fails and the files are left untouched. Fix or remove the file and restart.

### Backups

Stop the container (or scale the deployment to zero) and copy the whole `/data` directory. Copying `omni-cd.db` alone while Omni CD is running can produce an inconsistent backup, because recent writes may still be in `omni-cd.db-wal`.
