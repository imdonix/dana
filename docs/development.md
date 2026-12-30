# Development & operations

This guide collects the technical details for building, running, configuring, and shipping dana from source. If you only want to try dana, use the one Docker command in the root [README](https://github.com/imdonix/dana/blob/main/README.md).

## Documentation map

All documentation is embedded in the dana binary and served as raw Markdown. Sources live in this `docs/` directory.

| Path | Content |
| --- | --- |
| `/llms.txt` | Entry index, credentials, five-step agent workflow, schema-change contract |
| `/docs/admin-api.md` | Master-key endpoints, schema preview/apply, purge confirmation, dashboard publishing/rotation |
| `/docs/schemas.md` | Schema format, constraints, limits, `display_name`, compatibility matrix, purge examples, full game schema |
| `/docs/ingestion.md` | Batch envelope, validation, error codes, idempotency, schema-drift alerts, CORS |
| `/docs/dashboard.md` | Single-HTML contract, import map, `@dana/ui` library, `@dana/dashboard` SDK, host shell, CSP rules |
| `/docs/querying.md` | Query ops, metrics, filters, search, buckets, limits, response shapes, SDK mapping, delete endpoint |
| `/docs/examples/game.md` | End-to-end game walkthrough including a breaking schema change |
| `/docs/examples/dashboard.html` | Working starter dashboard (served as plain text) |
| `/docs/development.md` | This guide: local build, architecture, configuration, Docker, Helm, tests |

## Local development

Requirements: Go 1.26+, Node 24+, npm. Helm 3 is optional for chart checks.

```bash
# Builds web/ with Vite, then embeds web/dist into the Go binary.
make build

export DANA_MASTER_KEY="$(openssl rand -base64 48)"   # at least 32 characters; keep it secret
./bin/dana
# listens on :8080; SQLite database ./dana.db
```

Open <http://localhost:8080/> for the documentation UI. Agents should start at <http://localhost:8080/llms.txt> and fetch raw guides such as <http://localhost:8080/docs/dashboard.md>.

The basic lifecycle is fully worked through in [`examples/game.md`](https://github.com/imdonix/dana/blob/main/docs/examples/game.md):

```bash
export DANA_URL=http://localhost:8080
# 1. Create an application with the master key
curl -sS -X POST "$DANA_URL/v1/admin/apps" -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H 'Content-Type: application/json' -d '{"name":"Aurora Runner"}'
# 2. Preview and apply a schema (see docs/schemas.md)
# 3. Ingest events with the application's public key
curl -sS -X POST "$DANA_URL/v1/ingest" -H "Authorization: Bearer $PUBLIC_KEY" \
  -H 'Content-Type: application/json' -d @events.json
# 4. Publish a dashboard and open the returned URL with #k=<dashboard token>
curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/dashboard" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" -H 'Content-Type: application/json' \
  -d "$(jq -Rs '{html: .}' dashboard.html)"
```

A deployment master key creates applications. Each application gets a public ingestion key to embed in its game or app. With the master key you publish per-application event schemas and a single-file HTML dashboard. Applications send events tagged with a stable `device_id`; dashboards query data through a scoped sharing token. Schemas support an optional human-readable `display_name` per event type for header and browser labels while keeping the raw event key as the stable API/URL identifier. Schema changes are classified before applying; breaking changes explicitly purge only events that no longer satisfy the new schema, and stale clients receive structured ingestion errors.

## Architecture

```text
cmd/dana/                 Go entry point (config, graceful shutdown)
internal/
  auth/                   master key verification, token generation/hashing
  config/                 DANA_* environment configuration + validation
  query/                  schema-aware query validation, SQL compilation/execution, percentiles
  ratelimit/              per-application token bucket for ingestion
  schema/                 schema format, payload validation, compatibility diff
  server/                 HTTP routes, auth middleware, CSP, handlers, docs/static serving
  store/                  SQLite migrations + transactional domain operations
  timeutil/               canonical fixed-width UTC timestamp format
web/                      Vite workspace (separate npm project)
  index.html              documentation UI entry
  host.html               dashboard host shell entry (header, default dashboard frame, data browsers)
  src/docs/               human-facing documentation UI
  src/host/               host shell React app + host.css (app-branded header, event-type nav, theme toggle, data browser with search/filter/delete)
  src/sdk/                @dana/dashboard data SDK + React hook
  src/ui/                 @dana/ui glass component library + component CSS
  src/vendor/             React/ReactDOM/Recharts/htm entry wrappers
  scripts/build.mjs       Vite build sequence into web/dist/
  embed.go                //go:embed all:dist (build-time embedded into Go)
docs/                     Markdown guides + examples, embedded via docs/embed.go
e2e/                      Atlas Arcade example app + API/Chromium end-to-end test
deploy/helm/dana/         Helm chart + README
.github/workflows/        ci.yml, release.yml (Docker Hub multi-arch)
```

### Build-time web embedding

`web/` is a standalone Vite project. `npm run build` runs three Vite builds into `web/dist/`:

1. **React runtime** → `/vendor/react.js` and `/vendor/react-jsx-runtime.js` (single shared React instance for the import map).
2. **Hosted browser modules** → `/vendor/react-dom-client.js`, `/vendor/recharts.js`, `/vendor/htm-react.js`, `/vendor/dana-dashboard.js`, `/vendor/dana-ui.js`, plus the UI stylesheet.
3. **HTML apps** → `dist/index.html` (docs UI) and `dist/host.html` (dashboard host shell) plus hashed immutable JS/CSS under `assets/`.

`web/embed.go` embeds `dist` with `//go:embed all:dist`; `cmd/dana` passes `fs.Sub(web.Dist, "dist")` to the server. The binary serves:

- `/` documentation UI
- `/assets/*`, `/vendor/*` static runtime assets (vendor served `no-cache` because filenames are stable; hashed assets are immutable)
- `/d/{dashboard_id}` host shell: header + default uploaded dashboard in `/d/{dashboard_id}/frame` (host CSP: `script-src 'self'`, `frame-src 'self'`, `frame-ancestors 'none'`)
- `/d/{dashboard_id}/data/{event_type}` built-in data browser for every schema event type (reachable directly from its header item)
- `/llms.txt`, `/docs/*` raw docs

The repo tracks only `web/dist/.gitkeep`; real assets are generated by `make web`, the Docker build, and CI. `go:embed` still compiles on a clean checkout, and the server shows a "web UI not built" page until `npm run build` is run.

### SQLite model

Tables: `apps`, `schema_revisions`, `events`, `dashboards`, plus `schema_migrations`. Events store `app_id`, `type`, `device_id`, canonical `occurred_at`/`received_at`, acceptance `schema_revision`, optional `idempotency_key` (unique per app), and canonical `payload_json`. Indexes cover `(app_id, type, occurred_at)`, `(app_id, device_id, occurred_at)`, and the partial unique idempotency index. WAL mode, foreign keys, busy timeout. Write operations are serialized through one Go mutex and transactions; pure-Go `modernc.org/sqlite` avoids cgo so the binary is static and arm64 images cross-compile without QEMU.

SQLite means one active dana process per database volume. Run one replica; horizontal scaling would require a shared database backend.

### Dashboard runtime: host shell, default page, and data browsers

Every published dashboard is served through dana's Vite-built host shell:

- `GET /d/{id}#k=<token>` (the sharing link) is the **default main dashboard page**: the always-present system header above an iframe loading the uploaded HTML from `GET /d/{id}/frame#k=<token>`.
- **System header:** app branding that is always shown (generated initial mark + app name, both linking back to the default Dashboard even on mobile); **Dashboard** (active by default); **one direct header item per schema event type**, labeled by the schema's optional `display_name` or the raw key when absent (`Error Report`, `FPS Sample`, `Health Ping`, `Purchase`, `Session Complete` in the example; horizontally scrollable nav when there are many, second row on mobile); `schema vN` badge; and the **only light/dark mode toggle**. Links always use the raw-key data-browser URL, and the tooltip shows the raw key when a display name differs.
- Each event-type item opens `GET /d/{id}/data/{event_type}#k=<token>`, dana's built-in data browser: title from `display_name` (raw fallback), eyebrow showing the raw event type key and schema revision, and a compact table card. It shows raw records newest-first over all stored events (`range: {all: true}`), paginated 25 per page by default (`rows` `limit` + `offset`; rows-per-page selector 10/25/50/100, First/Previous/Next/Last), columns `occurred_at`, `device_id`, every schema field with its type, `event_id`, and per-row Delete actions in the final `actions` column; booleans as badges; missing optional fields as `—`; payload-free events with metadata/record/actions only. `/d/{id}/data` opens the first event type. There is no event-type selector in the browser toolbar—switch types from the header.
- **Filters + search:** every payload column header has a filter button that opens an anchored popover pre-filled for that field; the toolbar also has **Filter**, active-filter chips with remove/clear controls, a `SearchField` backed by `rows` `search` (case-insensitive substring match across `device_id`, `event_id`, and every schema field value; booleans matched as true/false; `%`/`_` literal), and **Refresh**. Results combine filters and search; totals, pagination, and empty states reflect the matching set. Search and filters are server-side.
- **Delete:** each row has a subtle trash action in the final column that opens a confirmation dialog naming the event type display name and raw id. Cancel leaves data intact; Delete permanently calls `sdk.deleteEvents` / `POST /v1/dashboard/events/delete` for that record, refreshes the table/totals, and steps back a page if needed. Deletion is permanent, scoped to the token's app and event type, up to 100 ids per call. The dashboard token therefore grants read + raw-event deletion for its application; treat sharing links as sensitive capabilities.
- Header navigation is SPA-style with the History API and keeps `#k=<token>` in the URL. The uploaded dashboard owns only its page content: examples render no own header/brand bar/ThemeToggle, placing filters/range/Refresh in a content toolbar. Theme changes propagate between the header and dashboard iframe through `localStorage` storage events.
- After a schema update, header items and data browsers update automatically: adding or changing `display_name` updates the header label without changing URLs or breaking compatibility; removed types vanish from the header and their old browser URL shows "Event type not found"; removed fields disappear from columns and purged rows disappear from totals.
- CSP layers: the host shell uses `script-src 'self'`, `frame-src 'self'`, `frame-ancestors 'none'` and `X-Frame-Options: DENY`; the uploaded dashboard frame keeps inline script/style for its import map/htm content with `frame-ancestors 'self'` and `X-Frame-Options: SAMEORIGIN`. Tokens stay in URL fragments and are never sent to the server on page navigation.

The uploaded dashboard itself is a single HTML file with an inline import map:

```json
{
  "imports": {
    "react": "/vendor/react.js",
    "react/jsx-runtime": "/vendor/react-jsx-runtime.js",
    "react-dom/client": "/vendor/react-dom-client.js",
    "recharts": "/vendor/recharts.js",
    "htm/react": "/vendor/htm-react.js",
    "@dana/dashboard": "/vendor/dana-dashboard.js",
    "@dana/ui": "/vendor/dana-ui.js"
  }
}
```

- Use `htm/react` tagged templates instead of JSX — no compiler or `eval` is allowed by CSP.
- `@dana/ui` provides `Page`, `Grid`, `GlassCard`, `ChartCard`, `StatCard`, `DataTable`, `SegmentedControl`, `Select`, `SearchField`, `Button`, `Badge`, `ThemeToggle`, `EmptyState`, `ErrorState`, `Skeleton`, `Spinner`, `useTheme`, `formatNumber`, and `formatDuration`. The Apple-inspired glass design uses soft aurora backgrounds, frosted cards, pill controls, calm motion, responsive grids, and persisted light/dark themes.
- `@dana/dashboard` provides the singleton `dana` client (reads the dashboard token from `#k=` automatically), `DanaClient`, `useDanaQuery` for cancellable fetching with loading/error/refresh, and `deleteEvents` for scoped raw-event deletion. `dana.schema` returns event definitions with optional `display_name` and `description`.
- Dashboards cannot load external scripts, fonts, images, or call cross-origin URLs. CSP also blocks `eval`, frames, forms, and base URL changes.

## Configuration

All settings are environment variables. `DANA_MASTER_KEY` is required.

| Variable | Default | Purpose |
| --- | --- | --- |
| `DANA_MASTER_KEY` | required | Deployment master key, at least 32 characters. Use `openssl rand -base64 48`. |
| `DANA_ADDR` | `:8080` | HTTP listen address. |
| `DANA_DB_PATH` | `./dana.db` | SQLite file path. Use `/var/lib/dana/dana.db` in Kubernetes. |
| `DANA_PUBLIC_URL` | empty | Optional absolute base URL for returned dashboard links. |
| `DANA_MAX_INGEST_BYTES` | `262144` | Maximum ingestion request wire body. |
| `DANA_MAX_INGEST_BATCH` | `100` | Maximum events per batch. |
| `DANA_MAX_FUTURE_SKEW` | `5m` | Maximum future `occurred_at` allowance. |
| `DANA_MAX_EVENT_AGE` | `0s` | Maximum event age; `0s` disables the past limit. |
| `DANA_INGEST_RATE_PER_SEC` | `50` | Per-application ingestion request rate; `0` disables limiting. |
| `DANA_INGEST_BURST` | `100` | Per-application token-bucket burst. |
| `DANA_MAX_SCHEMA_BYTES` | `262144` | Maximum decoded schema JSON size. |
| `DANA_MAX_DASHBOARD_BYTES` | `1048576` | Maximum dashboard HTML bytes. |
| `DANA_QUERY_MAX_RANGE_DAYS` | `366` | Maximum query time span. |
| `DANA_QUERY_MAX_ROWS` | `1000` | Maximum grouped/timeseries rows per query. |
| `DANA_QUERY_MAX_RAW_ROWS` | `200` | Maximum rows from the raw `rows` op. |
| `DANA_QUERY_MAX_SCAN_ROWS` | `250000` | Maximum events in a query scope before rejection. |
| `DANA_QUERY_TIMEOUT` | `15s` | Per-query time limit. |
| `DANA_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |

Durations use Go syntax (`30s`, `5m`, `720h`). Startup fails closed on invalid configuration or a missing/short master key. Logs contain method, path, status, duration, and bytes only — never headers, bodies, query strings, or tokens.

## Docker and Docker Hub (multi-arch)

```bash
docker build -t imdonix/dana:dev .
docker run --rm -p 8080:8080 -e DANA_MASTER_KEY="$(openssl rand -base64 48)" imdonix/dana:dev
```

`Dockerfile` builds the Vite assets on `$BUILDPLATFORM`, then cross-compiles Go for `$TARGETOS`/`$TARGETARCH` (`CGO_ENABLED=0`) and copies the static binary into distroless `nonroot`. That lets `linux/amd64` and `linux/arm64` images build without QEMU emulation.

```bash
# Verify multi-platform build (requires a docker-container buildx builder)
docker buildx create --name dana-builder --driver docker-container --use --bootstrap
docker buildx build --platform linux/amd64,linux/arm64 -t imdonix/dana:dev .
```

Publishing is automated in [`.github/workflows/release.yml`](https://github.com/imdonix/dana/blob/main/.github/workflows/release.yml). Add a repository secret **`DOCKERHUB_TOKEN`** (a Docker Hub access token for user `imdonix` with read/write permission) under *Settings → Secrets and variables → Actions*, then either:

- run the **release** workflow manually (`workflow_dispatch`) to push `latest` + `sha-<commit>` from the selected branch, or
- push a version tag such as `v1.0.0` to push `1.0.0`, `1.0`, `sha-<commit>`, and `latest`. The workflow publishes `imdonix/dana` for `linux/amd64` and `linux/arm64`.

## Kubernetes (Helm)

Chart: [`deploy/helm/dana`](https://github.com/imdonix/dana/blob/main/deploy/helm/dana/README.md). It hardcodes one replica and the `Recreate` strategy, mounts a PVC at `/var/lib/dana`, uses `/healthz` and `/readyz` probes, supports Ingress, uses an existing or generated master-key Secret, and runs the container non-root with a read-only root filesystem.

```bash
helm upgrade --install dana deploy/helm/dana --namespace dana --create-namespace \
  --set masterKey.existingSecret=dana-master-key \
  --set config.publicUrl=https://dana.example.com \
  --set ingress.enabled=true --set ingress.className=nginx \
  --set 'ingress.hosts[0].host=dana.example.com'
```

Use `masterKey.existingSecret` in real deployments. By default the chart can generate and preserve a key via Helm lookup, which does not work reliably under GitOps templating. Read the chart README for persistence retention, backup/restore, and ingress body-size notes.

## End-to-end example app (Atlas Arcade)

[`e2e/`](https://github.com/imdonix/dana/blob/main/e2e/README.md) contains a complete example application and its end-to-end test:

- [`e2e/example/schema.json`](https://github.com/imdonix/dana/blob/main/e2e/example/schema.json) — an `Atlas Arcade` game schema exercising readable `display_name` labels, every field type (`string`, `number`, `integer`, `boolean`, `timestamp`), required and optional fields, every constraint kind (`enum`, `min_length`, `max_length`, `min`, `max`), and a payload-free event (`fields: {}`).
- [`e2e/example/client.mjs`](https://github.com/imdonix/dana/blob/main/e2e/example/client.mjs) — a small game-like client using the application public key, plus a deterministic generator for 199 events across six platforms and relative time windows, including boundary-valued edge events and omitted optional fields.
- [`e2e/example/dashboard.html`](https://github.com/imdonix/dana/blob/main/e2e/example/dashboard.html) — the full glass dashboard: every SDK query operation, every `@dana/ui` component, all four ChartCard/DataTable states, filters, range control, refresh/reset/error controls, tables, tooltips, and responsive layout. The dashboard itself has no header or theme toggle; those live in the host shell.
- [`e2e/run.mjs`](https://github.com/imdonix/dana/blob/main/e2e/run.mjs) — runs the compiled dana binary against a temporary database, deploys the app through the master API, ingests the generated dataset via the client, validates every rejected constraint case, checks query answers against independently computed JavaScript expectations, and drives the dashboard and data browsers in real Chromium via Playwright: no console errors, no external requests, CSP headers, chart rendering, computed stat values, dark-mode persistence, live filter/range updates, display-name labels, search and delete confirmation, mobile overflow, then a compatible schema update followed by a breaking purge with stale-client alerts, token rotation, HTML updates, disable/enable, and public-key rotation.

```bash
make e2e     # builds web + bin/dana, installs e2e dependencies, runs the E2E suite
# requires Chromium / Google Chrome; set E2E_ARTIFACTS=/tmp/dana-e2e-artifacts to save screenshots
```

The suite currently performs **673 checks**.

## Tests and checks

```bash
make test          # builds Vite assets, then runs all Go tests
make e2e           # end-to-end API + Chromium example app test (673 checks)
go test ./... -count=1
go vet ./...
helm lint deploy/helm/dana && helm template dana deploy/helm/dana >/dev/null
(cd web && npm run typecheck && npm run build)
```

Go tests cover admin auth boundaries, schema preview/apply and atomic purge behavior, schema `display_name` validation/normalization, schema-drift alerts, ingestion validation/idempotency/limits/CORS, dashboard token lifecycle, query operations and limits, SQL-injection-shaped inputs, raw-event delete auth/isolation, CSP/security headers, embedded docs, and vendor assets. `web` typechecking covers the SDK, UI library, docs UI, and host shell. GitHub Actions CI runs web typecheck/build, Go tests, Go vet, the Atlas Arcade browser E2E suite, and Helm lint/render.

## Release checklist

1. Update the Helm chart version in `deploy/helm/dana/Chart.yaml`.
2. Ensure `go test ./...`, `make e2e`, and web typecheck/build pass.
3. Push a release tag (`v1.0.0`) or run the release workflow manually, then confirm `imdonix/dana` multi-arch tags on Docker Hub.

## License

MIT — see [LICENSE](https://github.com/imdonix/dana/blob/main/LICENSE).
