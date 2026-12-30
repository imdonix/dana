# Dashboard authoring

A dashboard is one self-contained HTML document stored per application. Dana hosts it inside its dashboard shell, gives it pinned browser libraries from the same origin, serves it with strict Content-Security-Policy headers, and requires no build step, CDN, or JSX compiler.

This guide specifies the host shell and built-in data browsers, the HTML contract, the Apple-inspired glass design system (`@dana/ui`), the data SDK (`@dana/dashboard`), and the security rules. The complete working starter is available at `/docs/examples/dashboard.html` (raw plain text) and in the repository at `docs/examples/dashboard.html`.

## Host shell: app-branded system header, default dashboard, per-event-type data browsers

Every dashboard published with `PUT /v1/admin/apps/{id}/dashboard` is automatically hosted by dana's **host shell**, built with Vite and served from the embedded web assets:

| URL | What it serves |
| --- | --- |
| `{DANA_URL}/d/{dashboard_id}#k=<token>` | **Default page:** the system header plus the uploaded main dashboard in an iframe (`/d/{dashboard_id}/frame#k=<token>`). |
| `{DANA_URL}/d/{dashboard_id}/frame#k=<token>` | Raw uploaded dashboard HTML (the iframe document). It imports its libraries via the import map as before. |
| `{DANA_URL}/d/{dashboard_id}/data/{event_type}#k=<token>` | System header + the built-in data browser for that schema event type, shown in the host content area. |
| `{DANA_URL}/d/{dashboard_id}/data#k=<token>` | Opens the first event type in the active schema alphabetically. |

The **system header** is always present above the page content:

- **App branding, always shown:** a generated application mark (first letter of the app name) and the **application name**. Both link back to the default main dashboard, so the dashboard is reachable by the app name as well as by the Dashboard item. On mobile the brand stays visible (it only ellipsizes for very long names).
- **Dashboard:** a nav item for the uploaded main dashboard. It is the default route and is active when no data browser is open.
- **One direct header item per event type:** every event type in the active schema appears as its own header link (alphabetical by raw key). Its label is the event's `display_name` from the schema when defined, otherwise the raw event type key (e.g. `FPS sample`, `Session complete`; or `fps_sample`, `session_complete` when no display name is set). The link URL always uses the raw event type key; the tooltip shows the raw key when it differs from the label. There is no dropdown. The active item is highlighted. When there are more types than fit, the nav strip scrolls horizontally (on mobile it moves to a second row inside the header); on desktop it stays in one slim bar.
- **Right side:** the active `schema vN` badge (desktop) and the **light/dark mode toggle**. The system header is the single place for theme control.
- The header stays fixed while scrolling. The main dashboard iframe fills the remaining viewport; data-browser pages scroll normally beneath the header.

The application name, revision, and event labels come from `GET /v1/dashboard/schema`, which returns `app: {id, name}` and the schema (`events.<type>.display_name` is optional; the raw key is the fallback). Header navigation is client-side (History API), keeps `#k=<read_token>` in the URL, and generated links include the fragment so copying/reopening any header item still works. Without a usable token/schema the header shows the brand fallback, the Dashboard item and the theme toggle, but no event items yet.

### What the built-in data browser contains

Each event type's browser is generic, trivial, and maintained by dana — you never write code for it in dashboard HTML:

- **Hero:** title = event `display_name` (or the raw event type key when omitted), eyebrow = `Data browser · <raw_event_type> · schema revision N` when a display name is set (otherwise `Data browser · schema revision N`), subtitle referencing the raw `event_type` and explaining search/filter/delete/pagination, footer with the current total.
- **Toolbar:** the `SearchField` (server-side search), **Filter** (also available as a filter icon in each payload column header), and **Refresh**. There is **no event-type Select** and no ThemeToggle here: switch event types from the system header, and light/dark mode lives in the system header only.
- **Table columns:** `occurred_at` (timestamp), `device_id` (device), then **every field of the event type alphabetically** with its schema type under the column name, `event_id` (record), and `actions` (delete, last column). Every payload column header has a filter button that opens an anchored filter popover pre-filled for that field; filters combine with search and can be removed via active-filter chips or cleared together. The table is compact enough to fit desktop width; on narrow screens it scrolls inside its card. Payload-free events (`fields: {}`) show only metadata, record id, and the Delete action.
- **Rows and pagination:** newest-first (`occurred_at DESC, event_id DESC`), 25 per page by default with a rows-per-page selector (`10`, `25`, `50`, `100`), across **all stored events** using the `rows` op with `range: { all: true }`, `limit`, and `offset` pagination (`Rows 26–50 of 116 · page 2 of 5`). First/Previous/Next/Last move through `offset` pages; the total comes from `meta.scanned`. Values are schema-normalized: numbers/integers/timestamps as monospace values, booleans as tinted badges, `—` for missing optional fields, strings shortened with tooltips.
- **Search:** type a term in the search field and press Enter (or use the browser's clear ×). The browser adds `search` to the `rows` query: a **case-insensitive substring match** across `device_id`, `event_id`, and every schema field value; boolean fields match `true`/`false`; `%`, `_`, and `\` in the term are literal. Search combines with filters. Pagination and totals reflect the matching set; `No records match this search` appears when nothing matches. Clearing the field restores all rows. Search is server-side and spans every stored record of the type, not just the current page.
- **Delete:** every row has a subtle trash **Delete** action in the final `actions` column. It opens a confirmation dialog naming the event type (display name when set) and raw event id and warning that deletion is permanent. **Cancel** leaves data untouched. **Delete permanently** calls `dana.deleteEvents` / `POST /v1/dashboard/events/delete` for that one record with the dashboard token, refreshes the table and totals, and steps back a page if the last row on a later page was removed. Deletion is scoped to that event type; a deleted row disappears from search results and from the unfiltered count.
- **States:** loading skeletons, error/retry panel, no-records and no-search-match empty states, no-schema state (`No schema published yet`), and `Event type not found` for a URL naming a type absent from the active schema (with a button to open the first valid type).

Header event items update with the schema: adding an event type adds a header item and browser automatically; removing a type drops its header item, and the old browser URL shows Event type not found. Removed fields disappear from browser columns; purged rows disappear from totals.

**The uploaded dashboard remains the default page and owns only its page content.** Do not render your own brand/top bar, navigation, or ThemeToggle inside dashboard HTML; dana's system header always supplies branding, Dashboard, every event type by name, and light/dark mode. Place page controls such as platform/range selects and Refresh in a content toolbar below the hero. Chart colors still call `useTheme()`: the system header's ThemeToggle updates `localStorage` (`dana-theme`), and the UI module's storage listener keeps the dashboard frame's `data-theme` and chart palette in sync.

**Sharing-link capability:** the dashboard token now authorises reading *and permanently deleting* raw events for its own application (via the built-in data browser or API). It still cannot administer the application, change schemas/dashboards, or ingest. Treat sharing links as sensitive capabilities and rotate them with `POST .../dashboard/rotate-token` if exposed.

## Required document structure

```html
<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>My application · Analytics</title>
    <link rel="stylesheet" href="/vendor/dana-ui.css" />
    <script type="importmap">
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
    </script>
  </head>
  <body>
    <div id="root"></div>
    <script type="module">
      import React, { useState } from "react";
      import { createRoot } from "react-dom/client";
      import { html } from "htm/react";
      // ... dashboard module code
      createRoot(document.getElementById("root")).render(/* React element */);
    </script>
  </body>
</html>
```

- The import map must be inline, appear before any module script, and contain exactly the mappings above. Paths are same-origin `/vendor/...` files served by dana. There is one import map per document.
- `/vendor/dana-ui.css` may also be auto-injected by `@dana/ui` when first imported if the link is absent, but linking it explicitly in `<head>` avoids a flash of unstyled content.
- Put the whole dashboard in this single HTML file. Inline `<style>` rules are allowed for custom styling.
- Any code before `createRoot` must be a real ES module. Top-level `await` works.

### Hosted modules

| Specifier | Contents |
| --- | --- |
| `react` | React 19 runtime, single shared instance, default and named exports |
| `react/jsx-runtime` | React JSX runtime (if generated code needs it) |
| `react-dom/client` | `createRoot`, `hydrateRoot` |
| `recharts` | Recharts (composable, declarative SVG charts) |
| `htm/react` | `html` tagged templates bound to React |
| `@dana/dashboard` | `dana`, `DanaClient`, `DanaError`, `useDanaQuery` |
| `@dana/ui` | Apple-inspired glass components, theme controller, formatting helpers |

Versions are pinned in `web/package.json` and built by Vite into `web/dist/vendor/`, then embedded into the Go binary at build time. No external network requests are needed.

## JSX-free authoring with `htm`

Use `html\`...\`` templates instead of JSX. There is no Babel or `eval` in the dashboard CSP.

```js
import React, { useState } from "react";
import { html } from "htm/react";
import { Page, StatCard, ChartCard } from "@dana/ui";

const view = html`
  <${Page} title="Player Pulse" subtitle="Live game telemetry">
    <${StatCard} label="Average FPS" value=${58.4} hint="last 7 days" />
    <${ChartCard} title="Frame rate" loading=${false}>chart content<//>
  <//>
`;
```

- Component tags are `<${Component} ...>children<//>` and self-closing `<${Component} ... />`; lowercase tags are normal HTML/SVG elements.
- Props use `prop=${value}` for expressions and `prop="text"` for strings. Objects, arrays, and functions are passed the same way: `tone=${"green"}`, `tick=${{ fill: "#888" }}`, `onChange=${setValue}`.
- HTML-style attributes can be written as strings: `class`/`className`, `stroke-dasharray`, etc. React props are camelCase (`strokeWidth`, `dataKey`, `activeDot`).
- Use fragments `html`\`<${A} /><${B} />\`` or arrays for lists: `${items.map((item) => html\`<li key=${item.id}>${item.name}</li>\`)}`.

## The Apple-inspired glass design system (`@dana/ui`)

`@dana/ui` provides the visual language and generic dashboard building blocks. It is intentionally Apple-like: generous whitespace, large bold display titles with tight tracking, frosted translucent panels, rounded pill controls, subtle layered shadows, soft color glows behind the page, system fonts, and calm motion. Light and dark appearances are both supported, following `prefers-color-scheme` until the user picks a theme; the choice persists in `localStorage` under `dana-theme`.

The stylesheet defines CSS variables on `html[data-theme="light"]` and `html[data-theme="dark"]`, including `--dana-accent`, `--dana-purple`, `--dana-green`, `--dana-orange`, `--dana-red`, `--dana-teal`, `--dana-glass`, `--dana-glass-strong`, `--dana-glass-border`, `--dana-radius-xl`, `--dana-text`, and `--dana-text-2`. You can override them in your own later `<style>` block for brand-specific accents, or add `className`/`style` to components. Chart SVG attributes need concrete colors; the starter uses `useTheme()` with a small `palette(theme)` function so Recharts colors switch with the theme.

### Components

| Export | Purpose and key props |
| --- | --- |
| `Page` | Whole-page shell. `title` (required), `subtitle`, `eyebrow`, `brand` (ReactNode on the left of the frosted top bar), `actions` (right side of the top bar, e.g. range control and theme toggle), `footer`, `children`, `className`. Renders a sticky glass top bar, large hero title, centered max-1200px content column. |
| `Grid` | Responsive column grid: `columns` 1–4 (default 2), plus div attributes. Four-column grids collapse to two below 1040px and all grids collapse to one below 760px. |
| `GlassCard` | Frosted glass surface. `padding`: `none`, `sm`, `md`, `lg`; accepts standard div props. |
| `ChartCard` | Glass card for charts with built-in states. `title`, `subtitle`, `actions`, `loading`, `error` (`Error` or string), `onRetry`, `empty`, `emptyTitle`, `emptyMessage`, `footer`, `className`. Renders shimmer skeletons while loading, a styled error with retry, or an empty state; otherwise renders `children`. Body minimum height is 260px. |
| `StatCard` | Headline metric card. `label`, `value`, `hint`, optional `icon` ReactNode, `tone` (`accent`, `green`, `orange`, `red`, `purple`, `teal`, `neutral`), `loading`. Large tabular-number value, tinted icon tile, muted hint. |
| `DataTable` | Glass table. Generic over row type: `columns` (`{key, label, align?, mono?, render(row)}`), `rows`, `rowKey(row, index)`, optional `title`, `subtitle`, `actions`, `loading`, `error`, `onRetry`, `emptyTitle`, `emptyMessage`, `maxHeight`, `className`. Includes skeleton rows, sticky header, error state, and empty state. |
| `SearchField` | Glass pill search input with search icon and clear button. Props: `value`, `onChange(value)`, `onSubmit()` (called on Enter), `onClear?()`, `placeholder?`, `ariaLabel?`, `className?`. Used by the built-in data browser; useful in dashboard content toolbars too. |
| `SegmentedControl` | Pill selector. `options` (`{label, value}[]`), `value`, `onChange(value)`, `ariaLabel`, `size` (`sm`/`md`), `className`. Supports Left/Right arrow keys. Generic over string values. |
| `Select` | Glassy native select: `options` (`{label, value}[]`), `value`, `onChange(value)`, `ariaLabel`, `className`. Use for platform or event filters. |
| `Button` | Pill button. `variant`: `primary`, `secondary` (default), `ghost`, `danger`; `size`: `sm`/`md`; `loading`; native button props. |
| `Badge` | Small tinted status pill: `tone`, `dot` boolean, `children`, `className`. Use for legends, live/schema states, platform labels in tables. |
| `EmptyState` | Icon + `title`, `message`, optional `action` ReactNode. |
| `ErrorState` | Styled alert block: `title`, `message`, `onRetry`, `retryLabel`. |
| `ThemeToggle` | Round glass icon button that switches light/dark and updates all `useTheme()` consumers. It is rendered by dana's system header; dashboard HTML must **not** add its own ThemeToggle. |
| `useTheme()` | `{theme, setTheme(theme), toggle()}` shared theme state. Use `theme` to choose Recharts palette colors. |
| `Skeleton` | Shimmer placeholder: `width`, `height`, `radius`, `style`, `className`. |
| `Spinner` | Small spinning indicator: `size`. |
| `formatNumber(value, options?)` | Locale number formatting with `"—"` for null/NaN. Options `{maximumFractionDigits?, compact?}`. |
| `formatDuration(ms)` | Compact human duration, e.g. `920 ms`, `2m 14s`, `3h 8m`, with `"—"` for null. |
| `cx(...parts)` | Tiny className join helper. |

Utility class names available in the stylesheet include `.dana-glass`, `.dana-mono` (tabular monospace), `.dana-brand-mark` (gradient glyph), `.dana-grid`, and `.dana-badge`.

### Recommended layout pattern

1. Do **not** add a brand/top bar, navigation, or ThemeToggle inside the dashboard. The system header already wraps the page with app branding, Dashboard, every event type item, and light/dark mode. Use `<${Page} eyebrow=... title=... subtitle=... footer=...>` without `brand`/`actions`.
2. Put page controls in a simple content toolbar below the hero: a `<${Select}>` for one high-value filter, a `<${SegmentedControl}>` for time range, and a Refresh `<${Button}>`. On mobile these wrap naturally.
3. A 4-column `<${Grid}>` of `<${StatCard}>` headline metrics; a 2-column grid pairing a primary time-series chart with a breakdown; another pairing a distribution, a table, or a state playground.
4. Feed `ChartCard`/`DataTable` with `loading`, `error`, `onRetry`, and empty flags from `useDanaQuery`. Use `useTheme()` only for chart palettes (theme switching is done in the system header).
5. Keep the footer line noticing dana and the active schema revision.

## Data SDK (`@dana/dashboard`)

## Data SDK (`@dana/dashboard`)

A module loaded on the dashboard page exports a preconfigured singleton `dana`. It reads the dashboard token from the URL fragment (`#k=...`) automatically. It calls same-origin endpoints with `Authorization: Bearer <token>`, JSON encoding, and cancellation support.

```js
import { dana, useDanaQuery } from "@dana/dashboard";

const q = useDanaQuery(
  (signal) =>
    dana.timeseries({
      event: "fps_sample",
      interval: "hour",
      metrics: [
        { op: "avg", field: "fps", as: "avg_fps" },
        { op: "p95", field: "fps", as: "p95_fps" },
      ],
      range: { from: new Date(Date.now() - 7 * 86400000), to: new Date() },
      signal,
    }),
  [rangeKey, platform],
);
// q: { data, loading, error, refresh }
```

- `useDanaQuery(fetcher, deps)` behaves like an async effect with cancellation. When `deps` change, on unmount, or on `refresh()`, the previous request is aborted and stale results are ignored. `q.data` is the helper result, `q.loading` a boolean, `q.error` an `Error | null`, `q.refresh()` reruns. Always pass the provided `signal` to a `dana.*` method. Requests cancelled by abort do not set `error`.
- Methods: `dana.schema` (returns `{ revision, schema, app }`; each `schema.events[type]` includes optional `display_name` and `description`), `dana.summary`, `dana.timeseries`, `dana.breakdown`, `dana.distribution`, `dana.rows` (supports `search`, `offset`, `range.all`), `dana.deleteEvents({event, ids, signal?})` (permanently deletes up to 100 records of one event type through `POST /v1/dashboard/events/delete`, returning `{event, requested, deleted}`), plus raw `dana.query`. Options use camelCase (`groupBy`, `offset`, `search`, `range.from` as `Date|string`, `range.all: true` for all-time queries); see `/docs/querying.md` for every field, metric, filter, limit, and response shape.
- Helpers return the `data` object merged with `meta` and `schema_revision`: summary has `values`; timeseries/breakdown have `rows` and `truncated`; distribution has `buckets` and `stats`; rows have `rows` and `truncated` (including `event_id`, `device_id`, `occurred_at`, `data`).
- Failures throw `DanaError` with `status` (HTTP status or 0), `code`, `message`, `details`. Codes include `missing_token`, `network_error`, `invalid_query`, `query_scan_limit_exceeded`, `query_timeout`, `schema_not_published`, `app_disabled`, `invalid_read_token`.
- For advanced use: `new DanaClient({ token?, baseUrl?, fetch? })`, `setToken(token)`, `setBaseUrl(baseUrl)`.

### Chart pattern

Recharts needs a sized parent. Use a wrapper with a fixed height and a responsive container:

```js
const rows = (q.data?.rows ?? []).map((row) => ({
  label: new Date(row.bucket).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }),
  avg: row.values.avg_fps,
}));
// inside ChartCard children:
html`
  <div style=${{ height: 300 }}>
    <${ResponsiveContainer} width="100%" height="100%">
      <${AreaChart} data=${rows}>
        <${XAxis} dataKey="label" tickLine=${false} axisLine=${false} />
        <${YAxis} tickLine=${false} axisLine=${false} />
        <${Tooltip} />
        <${Area} type="monotone" dataKey="avg" stroke="#0071e3" fill="#0071e3" fillOpacity=${0.15} />
      <//>
    <//>
  </div>
`;
```

Get theme-aware chart colors from `const { theme } = useTheme()`. Style Recharts tooltips/cursors with `contentStyle`, `labelStyle`, and `cursor` (the starter does this for a frosted tooltip look). `Cell` children inside `Bar` provide per-bar colors; avoid whitespace/text nodes inside `<${Bar}>` apart from the mapped `Cell` list.

For a dashboard on a schema that is not yet published, every query errors; show the query error states until a schema exists.

## Minimal complete example

With the head from "Required document structure" above, this body module is a working dashboard:

```html
<div id="root"></div>
<script type="module">
  import React, { useState } from "react";
  import { createRoot } from "react-dom/client";
  import { html } from "htm/react";
  import { dana, useDanaQuery } from "@dana/dashboard";
  import { Page, Grid, ChartCard, SegmentedControl } from "@dana/ui";
  import { ResponsiveContainer, AreaChart, Area, XAxis, YAxis, CartesianGrid, Tooltip } from "recharts";

  const ranges = [
    { label: "24h", value: "24h" },
    { label: "7d", value: "7d" },
  ];

  function App() {
    const [range, setRange] = useState("7d");
    const q = useDanaQuery(
      (signal) =>
        dana.timeseries({
          event: "fps_sample",
          interval: "hour",
          range: { from: new Date(Date.now() - (range === "24h" ? 86400000 : 7 * 86400000)), to: new Date() },
          metrics: [{ op: "avg", field: "fps", as: "avg_fps" }],
          signal,
        }),
      [range],
    );
    const rows = (q.data?.rows ?? []).map((row) => ({
      label: new Date(row.bucket).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }),
      fps: row.values.avg_fps,
    }));
    return html`
      <${Page}
        eyebrow="Live overview"
        title="FPS overview"
        subtitle="Average frame rate over time."
      >
        <div style=${{ display: "flex", flexWrap: "wrap", gap: 8 }}>
          <${SegmentedControl} ariaLabel="Time range" options=${ranges} value=${range} onChange=${setRange} />
        </div>
        <${Grid} columns=${1}>
          <${ChartCard}
            title="Average FPS"
            subtitle="Hourly buckets"
            loading=${q.loading}
            error=${q.error}
            onRetry=${q.refresh}
            empty=${rows.length === 0}
          >
            <div style=${{ height: 320 }}>
              <${ResponsiveContainer} width="100%" height="100%">
                <${AreaChart} data=${rows} margin=${{ top: 8, right: 12, left: -12, bottom: 0 }}>
                  <${CartesianGrid} vertical=${false} strokeDasharray="3 6" stroke="rgba(127,127,127,.2)" />
                  <${XAxis} dataKey="label" tickLine=${false} axisLine=${false} />
                  <${YAxis} tickLine=${false} axisLine=${false} width=${40} />
                  <${Tooltip} />
                  <${Area} type="monotone" dataKey="fps" stroke="#0071e3" strokeWidth=${2.5} fill="#0071e3" fillOpacity=${0.14} isAnimationActive=${false} />
                <//>
              <//>
            </div>
          <//>
        <//>
      <//>
    `;
  }

  createRoot(document.getElementById("root")).render(html`<${App} />`);
</script>
```

## Publishing, links, and tokens

Upload through the master-key API:

```bash
jq -Rs '{ html: . }' dashboard.html |
  curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/dashboard" \
    -H "Authorization: Bearer $DANA_MASTER_KEY" \
    -H "Content-Type: application/json" -d @-
```

The response is `201` on first publish and `200` on update. Its `dashboard` object includes:

- `path` `/d/{dashboard_id}` — the default page: dana's host shell with the uploaded dashboard embedded at `/d/{dashboard_id}/frame`. The HTML document itself contains no analytics data.
- `url` — the full sharing link with `#k=<read token>`. Present only when a token was created or rotated; if `DANA_PUBLIC_URL` is set it is absolute, otherwise a path. Opening it shows the main dashboard by default; each event-type item in the header leads to that type's data browser at `/d/{dashboard_id}/data/{event_type}#k=<token>`.
- `token` — the raw read token itself (same condition).
- `version`, `updated_at`, `id`.

Open the sharing link to load the page: the host shell reads the fragment token for its header and links, passes it to the iframe URL (`/frame#k=...`), and the SDK inside the dashboard frame reads it for data calls. All data calls require it. The fragment is never sent to the server on page navigation and access logs contain only paths, not query strings or fragments. Header link navigation keeps the fragment token in the browser URL; the token grants read analytics access for that application, raw rows (`device_id`) in the built-in data browsers, and deletion of raw events through the browser's Delete action or `POST /v1/dashboard/events/delete`; treat the sharing link as a sensitive capability.

Updating HTML with `rotate_token: false` (or omitted) keeps the existing link valid. Set `rotate_token: true` or call `POST /v1/admin/apps/{app_id}/dashboard/rotate-token` to generate a new token; the old link's data calls immediately fail with `401 invalid_read_token`. Only a hash of the token is stored, so a lost URL must be replaced by rotation.

Limits and validation: HTML must be non-empty and at most `DANA_MAX_DASHBOARD_BYTES` (default 1 MiB). Apply/rotation errors: `404 app_not_found`, `404 dashboard_not_found`, `413 payload_too_large`, `422 invalid_dashboard`.

## Security and CSP restrictions

There are two content-security layers:

**Host shell** (`/d/{id}` default page and `/d/{id}/data[/{event_type}]`):

```text
default-src 'none';
script-src 'self';
style-src 'self' 'unsafe-inline';
img-src 'self' data:;
font-src 'self' data:;
connect-src 'self';
frame-src 'self';
base-uri 'none';
form-action 'none';
frame-ancestors 'none'
```

Set with `X-Frame-Options: DENY`, `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`. Only dana's built Vite assets execute; only same-origin dashboard frames may load. The host itself cannot be framed.

**Uploaded dashboard frame** (`/d/{id}/frame`, the uploaded HTML):

```text
default-src 'none';
script-src 'self' 'unsafe-inline';
style-src 'self' 'unsafe-inline';
img-src 'self' data:;
font-src 'self' data:;
connect-src 'self';
base-uri 'none';
form-action 'none';
frame-ancestors 'self'
```

Set with `X-Frame-Options: SAMEORIGIN`, `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`. The uploaded dashboard may only be framed by dana's same-origin host shell (or opened directly at `/frame` for debugging; the page itself contains no analytics data without the token).

Consequences for dashboard code:

- No external scripts, stylesheets, fonts, images, or frames. Use `/vendor/...` modules, inline CSS, `data:` image URIs, and system fonts. Do not add external CDN links; CSP blocks them. Do not nest iframes in dashboard HTML (`default-src 'none'` blocks them).
- No `eval`, `new Function`, or runtime JSX compilers. `htm` needs neither.
- All network requests must be same-origin. `fetch("https://other.example/...")` is blocked. Use dana's SDK helpers.
- Inline scripts and inline style attributes are allowed (`'unsafe-inline'` for script/style is required for the import map and AI-authored single file). React event handlers work normally; avoid unnecessary raw inline `onclick` attributes.
- Build the dashboard with the read token only; the master key and ingestion public key must never appear in HTML. CSP keeps any token/data inside the page from being sent to third parties, but anyone holding the sharing link can view the dashboard.
- The uploaded dashboard can only be framed by dana's same-origin host shell; external sites cannot frame the host or the dashboard frame. It cannot submit forms or set a base URL. Everything is served with `no-store`, so browsers do not cache old dashboards.
- Missing tokens produce SDK `DanaError` code `missing_token`; surface query errors with `ChartCard`/`DataTable` error states. On the default page this appears inside the uploaded dashboard frame; the built-in data browser shows its own read-token error panel instead.
- Do not add your own header, branding, navigation, ThemeToggle, or raw data browser. The system header is always present and owns app branding, Dashboard, per-event-type nav items, theme switching, and the data browsers (including search and delete). Dashboard HTML should focus on page content and its content toolbar.
