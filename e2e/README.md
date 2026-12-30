# Atlas Arcade — dana end-to-end example app

This directory contains a complete example application built on dana, plus the end-to-end test that runs it against a real dana server and a real Chromium browser. It is intended to exercise **every schema feature** and **every dashboard feature** in one cohesive demo.

| File | Role |
| --- | --- |
| `example/schema.json` | Atlas Arcade schema: readable `display_name` labels, all field types, required/optional fields, all constraint kinds, a payload-free event |
| `example/client.mjs` | Example game client (`AtlasArcadeClient`) plus deterministic demo event generator (`buildDemoEvents`) |
| `example/dashboard.html` | Full glass dashboard covering every SDK query operation, every `@dana/ui` export, and every ChartCard/DataTable state |
| `run.mjs` | End-to-end test: starts a temporary dana server, deploys Atlas Arcade through the APIs, ingests the data, drives the dashboard in Chromium, then exercises schema evolution and credential lifecycle |

## Run

```bash
# From the repository root: builds web/ with Vite, compiles bin/dana, runs the E2E suite.
make e2e
```

Requirements:

- Go + Node 24 (for `make e2e`'s build step)
- `bin/dana` compiled before `node e2e/run.mjs` directly
- A Chromium browser. On Linux the script uses an installed Google Chrome/Chromium by default; otherwise install Playwright's Chromium (`cd e2e && npx playwright install chromium`) or set `E2E_CHROME=/path/to/chrome`.

Optional environment variables:

| Variable | Meaning |
| --- | --- |
| `E2E_ARTIFACTS=/path` | Save full-page screenshots (`example-light.png`, `example-dark.png`, `example-states.png`, `example-mobile.png`) |
| `E2E_CHROME=/path/to/chrome` | Explicit browser executable |
| `DANA_BIN=/path/to/dana` | Use a prebuilt binary other than `bin/dana` |

The runner creates a temporary directory and database, uses a random port and random master key, and shuts the server down and deletes the temp files afterward. It prints each section and exits non-zero with the last 4 KB of server logs on failure.

## What the example covers

### Schema (`example/schema.json`)

| Event | Fields exercised |
| --- | --- |
| `fps_sample` (display `FPS Sample`) | required `number` with `min`/`max`/`unit`; required `string` with `enum`; optional `string` with `max_length`; optional `string` `enum` (`gpu_tier`, removed later); optional `boolean` |
| `session_complete` | required `string` with `min_length` **and** `max_length`; required `integer` with `min`/`max`; required `boolean`; required `timestamp`; optional `string` `enum`; optional `boolean` |
| `purchase` | required `string` with `max_length`; required `integer` with `min`/`max`; required `string` `enum`; optional `number` with `min`/`max` |
| `error_report` | required `string` `enum`; required `string` with `min_length` and `max_length`; required `boolean`; required and optional `timestamp`s |
| `health_ping` | `fields: {}` payload-free event with `data: {}` (removed later) |

The generator submits normal events across six platforms and relative time windows (inside 24 h, 1–7 d, and 8–14 d) plus **boundary events**: `fps 0` and `fps 600`, 64-character `level`, `session_id` lengths 3 and 40, `duration_ms` 0 and 86,400,000, `price_cents` 0 and 1,000,000, `discount_pct` 0 and 100, `message` lengths 1 and 200, missing optional fields (`level`, `region`, `is_premium`, `discount_pct`, `resolved_at`), `health_ping` with `data: {}`, and timestamps with non-UTC offsets.

The test then sends rejected payloads for every constraint kind and asserts the exact rejection code, field, and issue: required, unknown field, invalid type, min, max, enum, min_length, max_length, null, not_integer, invalid_timestamp, invalid device ID, invalid idempotency ID, bad/future `occurred_at`, missing/null data, and unknown event type.

Schema evolution coverage:

1. **Revision 1**: preview → apply all event types.
2. **Revision 2 (compatible)**: loosen `fps.max` 600 → 700 and add optional `session_complete.network_region`; preview reports every event kept and no confirmation required; a new `fps 650` payload and a session carrying `network_region` are accepted.
3. **Revision 3 (breaking)**: remove `fps_sample.gpu_tier` and remove `health_ping`. Preview reports exact keep/purge counts (all `gpu_tier`-bearing FPS events + all 10 pings purged; everything else kept). Apply without `allow_breaking: true` returns `409` and changes nothing. Apply with confirmation atomically purges exactly those events.
4. Stale clients get `schema_outdated` (old FPS shape with `gpu_tier`, including issues/hint/current revision) and `event_type_removed` (pings). Queries for the removed field/event return `invalid_query`; the dashboard keeps working against revision 3.

### Dashboard (`example/dashboard.html`)

All queries run through `@dana/dashboard` and `useDanaQuery`:

- `dana.schema`
- `summary`: count, avg, p95, count_distinct, sum, min/max/p50 via API tests, USD currency filter, fatal boolean filter
- `timeseries`: FPS avg + P95 buckets; grouped stacked sessions by `region` with `completed = true` filter
- `breakdown`: errors by `error_code` with limit + fatal badge
- `distribution`: 18-bin FPS histogram with P50/P90/P95/P99 stats
- `rows`: recent sessions table with selected fields and optional field omission

Across the example dashboard and the system host shell every `@dana/ui` component is exercised: the dashboard uses `Page` (content-only; no own top bar), `Grid`, `GlassCard`, `ChartCard`, `StatCard` (all four tones), `DataTable`, `SegmentedControl`, `Select`, `Button` (all variants + loading), `Badge`, `Spinner`, `formatNumber`, `formatDuration`, `useTheme`, `cx`; the host shell adds `ThemeToggle` (system header) and `SearchField` (data panel). `Skeleton`, `EmptyState`, and `ErrorState` render through the built-in states.

Host shell and built-in data browser checks in `run.mjs`:

- `/d/{id}` serves dana's app-branded system header (application initial + app name linking to the default Dashboard, active **Dashboard** item, **one direct item per event type using the schema `display_name`** — `Error Report`, `FPS Sample`, `Health Ping`, `Purchase`, `Session Complete` — for all five schema types, schema revision badge, and the system light/dark ThemeToggle) and the uploaded dashboard in the same-origin `/frame` iframe.
- The example dashboard has no header/brand bar/ThemeToggle of its own; its filters, range control, and Refresh sit in a content toolbar below the hero. Header ThemeToggle updates both the host and dashboard frame themes and persists across reload.
- Each event type is a direct header item labeled by `display_name` (links still target raw-key URLs), and the header has no Data dropdown. The built-in `fps_sample` browser uses the `FPS Sample` title and keeps `fps_sample` in the eyebrow; its toolbar has a `SearchField`, `Filter`, and `Refresh` but **no event-type Select**. It renders 25 raw rows, schema columns (`occurred_at`, `device_id`, `fps`, `platform`, `level`, `gpu_tier`, `frame_drop`, `event_id`, `actions`) with type labels and per-column filter icons, a Delete action per row, and pagination `Rows 1–25 of 116 · page 1 of 5`; Next shows different rows (`26–50`, page 2 of 5) and Previous returns.
- Switching to the `Session Complete` header item (raw path `/data/session_complete`) shows a 25-row page of 28 records, then a 3-row final page (`Rows 26–28 of 28 · page 2 of 2`) with Next disabled.
- The `Health Ping` header item opens the payload-free `health_ping` browser: 10 rows, metadata/record/actions columns, single page.
- Clicking the header **Dashboard** item or the application branding returns to the default main dashboard with charts reloaded and the token intact.
- After schema v3 removes `gpu_tier` and `health_ping`: the header has exactly four display-name items (no `Health Ping`); `/data/health_ping` shows an **Event type not found** state; the `FPS Sample` browser columns drop `gpu_tier`, totals recompute to the purged dataset, and the header Dashboard item returns to the working revision-3 dashboard.
- Missing-token: the dashboard frame shows SDK `missing_token` errors, the header has no event items but keeps branding + theme toggle, and `/data/fps_sample` shows a host-level read-token error panel. Mobile 390 px: app branding, theme toggle, every event-type header item (scrollable nav row), dashboard frame, and data browser have no horizontal page overflow.
- Search and delete (final section): the built-in data browser search field narrows `fps_sample` to the one freshly ingested record matching `level-v3`; Cancel in the permanent-delete confirmation keeps data; Delete permanently removes exactly that record, updates API/table totals, shows the empty-search state, and the deleted row disappears from search and unfiltered views. Boolean search `true` works; `%` is treated literally; clearing search restores all rows.

Browser checks in `run.mjs` (default dashboard inside the host frame):

- Dashboard loads inside the host frame with strict CSP, no console/page/request errors, and zero cross-origin/external requests.
- All four Recharts charts render; stat cards, hints, fatal badge, and table rows match values computed independently in JavaScript from the generated event dataset.
- Light → dark theme via the system-header `ThemeToggle`: host `data-theme`, dashboard-frame `data-theme` (via storage events), persisted `dana-theme`, frame background, and Recharts palette strokes change; the example has no own header or theme toggle; dark mode survives reload; returns to light.
- `SegmentedControl` 24 hours / 7 days / 30 days changes data and stat values; `Select` platform filter narrows FPS cards and updates hints.
- `ChartCard` Ready / Loading / Empty / Error states and retry; loading uses shimmer `Skeleton` bars.
- `DataTable` Rows / Loading / Empty / Error states and retry.
- Control kit: all four Button variants, seven Badge tones, Spinner; ghost button clears the platform filter; danger button triggers an error state; primary refresh and top-bar refresh show `loading`/Spinner state and reload data; secondary Reset view restores 7 days + all platforms + rows + Ready.
- Missing-token page shows SDK `missing_token` guidance through error states.
- Mobile 390 px viewport has no horizontal page overflow and retains all stat cards.
- After the breaking purge the same sharing link still works, shows revision 3 and refreshed values from kept events.
- Token rotation invalidates the old token; the updated dashboard HTML is served via the new rotated link.

Credential and operation coverage: master-only admin auth, read-token query auth, public-key ingest auth, CORS preflight, schema ETag/304, stale base revision conflict, dashboard token rotation and HTML update without rotation, application disable/re-enable, public-key rotation, and unknown/empty schema error handling.

The current suite performs **673 checks** and takes roughly 10–25 seconds after the binary is built.
