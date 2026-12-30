# dana Helm chart

Deploys [dana](https://github.com/imdonix/dana) as a single-replica Deployment with a SQLite database on a PersistentVolumeClaim.

**SQLite means one pod.** The chart deliberately hardcodes `replicas: 1` and the `Recreate` strategy. Do not add an HPA, a second Deployment, or a rolling update against the same ReadWriteOnce volume. To scale horizontally, dana needs a shared database backend, which is outside this chart.

## Install

```bash
# Production: create the master key Secret yourself (or with External Secrets / SOPS).
kubectl create namespace dana
kubectl -n dana create secret generic dana-master-key \
  --from-literal=masterKey="$(openssl rand -base64 48)"

helm upgrade --install dana deploy/helm/dana \
  --namespace dana \
  --set masterKey.existingSecret=dana-master-key \
  --set config.publicUrl=https://dana.example.com \
  --set ingress.enabled=true \
  --set ingress.className=nginx \
  --set 'ingress.hosts[0].host=dana.example.com' \
  --set 'ingress.tls[0].secretName=dana-tls' \
  --set 'ingress.tls[0].hosts[0]=dana.example.com'
```

For a local trial, omit `masterKey.existingSecret` and `ingress.*`; the chart generates a random 48-character key and stores it in a Secret:

```bash
helm upgrade --install dana deploy/helm/dana --namespace dana --create-namespace
kubectl -n dana port-forward svc/dana 8080:80
# open http://localhost:8080/ and http://localhost:8080/llms.txt
```

The generated key is preserved across `helm upgrade` using Helm's `lookup` of the installed Secret. This does **not** work reliably with `helm template | kubectl apply` or GitOps controllers that render manifests without cluster lookups — use `masterKey.existingSecret` there.

## Master key

| Value | Default | Meaning |
| --- | --- | --- |
| `masterKey.existingSecret` | `""` | Name of an existing Secret containing the master key. Recommended for all real deployments. |
| `masterKey.existingSecretKey` | `masterKey` | Key inside that Secret, used for both existing and chart-generated Secrets. |
| `masterKey.existingSecretKey` when no Secret is given | generated | Chart creates `<fullname>-master-key` with `randAlphaNum 48`; a `lookup` preserves it on upgrade. |

The master key is exposed only to the dana container as `DANA_MASTER_KEY`. It is not put in ConfigMaps, annotations, notes, or logs. Rotating the master key means updating the Secret and restarting the pod (`kubectl rollout restart deployment/dana`).

## Persistence and backups

| Value | Default | Meaning |
| --- | --- | --- |
| `persistence.enabled` | `true` | Mount a PVC at `persistence.mountPath`; if false, uses an `emptyDir` (ephemeral). |
| `persistence.existingClaim` | `""` | Use an existing claim instead of creating `<fullname>-data`. |
| `persistence.storageClass` | `""` | StorageClass for the chart-created PVC. |
| `persistence.accessModes` | `[ReadWriteOnce]` | Access modes for the chart-created PVC. |
| `persistence.size` | `5Gi` | Requested storage size. |
| `persistence.mountPath` | `/var/lib/dana` | Mount path; the database is `dana.db` inside it. |
| `persistence.retain` | `true` | Adds `helm.sh/resource-policy: keep` to the chart-created PVC so `helm uninstall` keeps analytics data. |

Because the chart-created PVC is retained on uninstall, a later install of the same release must either reference it with `persistence.existingClaim=<pvc-name>` or delete it first. The image runs as UID/GID `65532`; the pod security context uses `fsGroup: 65532` so the volume is writable.

SQLite is a single local file (WAL mode). There is no built-in replication or backup controller in this chart. For production, use volume snapshots (for example a `VolumeSnapshot` of the PVC) or a CronJob that makes a SQLite-consistent copy with `VACUUM INTO`/the online backup API. Do not copy only `dana.db` while WAL writes are active without the `-wal`/`-shm` files or a proper SQLite backup. Test restores regularly.

## Application configuration

All values under `config` become environment variables on the dana container. Changing `config`, the master key reference, or `persistence.mountPath` changes a pod-template checksum annotation and rolls the Deployment.

| Value | Env var | Default |
| --- | --- | --- |
| `config.publicUrl` | `DANA_PUBLIC_URL` (only when set) | `""` |
| `config.maxIngestBytes` | `DANA_MAX_INGEST_BYTES` | `262144` |
| `config.maxIngestBatch` | `DANA_MAX_INGEST_BATCH` | `100` |
| `config.maxFutureSkew` | `DANA_MAX_FUTURE_SKEW` | `5m` |
| `config.maxEventAge` | `DANA_MAX_EVENT_AGE` | `0s` (disabled) |
| `config.ingestRatePerSec` | `DANA_INGEST_RATE_PER_SEC` | `50` (requests/second per app; `0` disables) |
| `config.ingestBurst` | `DANA_INGEST_BURST` | `100` |
| `config.maxSchemaBytes` | `DANA_MAX_SCHEMA_BYTES` | `262144` |
| `config.maxDashboardBytes` | `DANA_MAX_DASHBOARD_BYTES` | `1048576` |
| `config.queryMaxRangeDays` | `DANA_QUERY_MAX_RANGE_DAYS` | `366` |
| `config.queryMaxRows` | `DANA_QUERY_MAX_ROWS` | `1000` |
| `config.queryMaxRawRows` | `DANA_QUERY_MAX_RAW_ROWS` | `200` |
| `config.queryMaxScanRows` | `DANA_QUERY_MAX_SCAN_ROWS` | `250000` |
| `config.queryTimeout` | `DANA_QUERY_TIMEOUT` | `15s` |
| `config.logLevel` | `DANA_LOG_LEVEL` | `info` |

`DANA_ADDR` is fixed at `:8080`; `DANA_DB_PATH` is `<persistence.mountPath>/dana.db`.

Durations use Go syntax (`30s`, `5m`, `720h`). `DANA_PUBLIC_URL` must start with `http://` or `https://`; set it so dashboard publish responses return absolute sharing links. The binary serves plain HTTP; terminate TLS at the Ingress or a service mesh.

## Networking, probes, and security

| Area | Values |
| --- | --- |
| Image | `image.repository` (`imdonix/dana`), `image.tag` (defaults to chart `appVersion`), `image.pullPolicy`, `imagePullSecrets` |
| Service | `service.type` (`ClusterIP`), `service.port` (`80` → container port `8080`) |
| Ingress | `ingress.enabled`, `ingress.className`, `ingress.annotations`, `ingress.hosts`, `ingress.tls` |
| Probes | Liveness `GET /healthz`, readiness `GET /readyz` on port `http` |
| Scheduling | `resources`, `nodeSelector`, `tolerations`, `affinity`, `podAnnotations`, `podLabels` |
| Identity | `serviceAccount.create`, `serviceAccount.name`, `serviceAccount.annotations`; token automount is disabled |
| Pod security | `podSecurityContext` (non-root `65532`, `fsGroup: 65532`, `RuntimeDefault` seccomp) |
| Container security | `securityContext`: no privilege escalation, read-only root filesystem, all capabilities dropped |

The image is distroless and has no shell, so the chart does not use `exec` probes or init containers. The root filesystem is read-only; only the data volume is writable. SQLite runs in WAL mode and writes its database, `-wal`, and `-shm` files on that volume.

**Ingress body size:** publishing a dashboard sends the HTML inside a JSON body (up to roughly 6× the decoded 1 MiB limit; the server accepts JSON escaping overhead). Many ingress controllers default to a 1 MiB request body. If you enable Ingress, raise the limit, for example with ingress-nginx:

```yaml
ingress:
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: 8m
```

Also consider proxy read/send timeouts for large schema purges (the reference binary has a 120-second HTTP write timeout).

## Operations checklist

- Point DNS/TLS at the Ingress and set `DANA_PUBLIC_URL` to the same external URL.
- Keep `replicas: 1`. Use `Recreate`; never mount the same SQLite data directory from multiple pods.
- Use `masterKey.existingSecret`; back up the master key separately from the database.
- Set up PVC snapshots or SQLite-consistent backups and test restoring them.
- Monitor `GET /readyz`; logs are structured logfmt on stdout (paths and status only; never tokens, bodies, or master keys).
- Rotate a leaked ingestion key with `POST /v1/admin/apps/{app_id}/public-key/rotate`; rotate a leaked dashboard link with `POST /v1/admin/apps/{app_id}/dashboard/rotate-token`.

## Upgrade and uninstall

```bash
helm upgrade dana deploy/helm/dana --namespace dana -f values.prod.yaml
helm uninstall dana --namespace dana
```

Uninstall removes the Deployment, Service, ServiceAccount, Ingress, and chart-generated Secret. The chart-created PVC and its data are retained by default (`persistence.retain=true`). To remove data permanently, delete the PVC explicitly.
