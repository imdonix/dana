# Dashboard queries

Dashboard data access uses the dashboard token, never the master key or application public key:

```
Authorization: Bearer <dashboard token>
```

Endpoints available to the dashboard token:

- `GET /v1/dashboard/schema` → `{"revision": n, "schema": {...}|null, "app": {"id": "app_...", "name": "..."}}` for the token's application. `app` supplies the application name shown in the dashboard system header and built-in data browsers.
- `POST /v1/query` → executes one schema-aware analytics query (all operations below).
- `POST /v1/dashboard/events/delete` → permanently deletes records of one event type in the token's application. This is what the Delete action in the built-in data browser calls.

The dashboard token therefore grants **read access and destructive raw-event deletion** for its own application. It cannot administer the application, change schemas/dashboards, or ingest. Treat dashboard sharing links as sensitive capabilities.

The browser SDK (`@dana/dashboard`) wraps both. There is no raw SQL endpoint, no CORS on read endpoints, and no access to another application's data. A disabled application returns `403 app_disabled`; an invalid or rotated token returns `401 invalid_read_token`. Queries before a schema is published return `409 schema_not_published`.

## Request shape

```json
{
  "op": "timeseries",
  "event": "fps_sample",
  "range": { "from": "2026-12-23T00:00:00Z", "to": "2026-12-30T00:00:00Z" },
  "filters": [{ "field": "platform", "op": "eq", "value": "windows" }],
  "metrics": [
    { "op": "avg", "field": "fps", "as": "avg_fps" },
    { "op": "p95", "field": "fps", "as": "p95_fps" }
  ],
  "interval": "hour"
}
```

Unknown keys in the request or nested filter/range/metric objects return `400 invalid_json`. Semantic problems return `422 invalid_query` with `details.issues` (`path`, `message`).

### Time range

`range` is optional: `{"from"?: RFC3339, "to"?: RFC3339, "all"?: true}`. The interval is half-open: `from <= occurred_at < to`.

- Neither bound: last 7 days ending at the current server time.
- Only `to`: `from = to - 7 days`.
- Only `from`: `to = current server time`.
- **All-time:** `{"all": true}` selects every stored event regardless of timestamp, bypassing the default 7-day window and the maximum span. It cannot be combined with `from` or `to`. This is what the built-in data browser uses so raw records older than a week remain visible. It is still subject to the scope scan cap.
- `from` must be earlier than `to`; invalid timestamps or ordering return `invalid_query`.
- Maximum span: `DANA_QUERY_MAX_RANGE_DAYS` (default 366 days).
- Returned `meta.from`, `meta.to`, and row `occurred_at` values are UTC canonical strings (`YYYY-MM-DDTHH:MM:SS.fffffffffZ`). Time buckets are UTC aligned and formatted `YYYY-MM-DDTHH:MM:SSZ`. For an all-time range, `meta.from`/`meta.to` are omitted and `meta.all: true` is present.

## Operations

| `op` | Required | Optional | Result `data` |
| --- | --- | --- | --- |
| `summary` | `metrics` | `filters`, `range` | `{"values": {alias: value}}` |
| `timeseries` | `metrics`, `interval` | `group_by` (max 2), `limit`, `filters`, `range` | `{"rows": [{bucket, group, values}], "truncated": bool}` |
| `breakdown` | `metrics`, `group_by` (1–3) | `limit`, `filters`, `range` | `{"rows": [{group, values}], "truncated": bool}` |
| `distribution` | `field` (numeric) | `bins`, `filters`, `range` | `{"buckets": [{lower, upper, count}], "stats": {...}}` |
| `rows` | — | `fields`, `limit`, `offset`, `search`, `filters`, `range` | `{"rows": [{event_id, device_id, occurred_at, data}], "truncated": bool}` |

Fields belonging to another operation (for example `group_by` on `summary`, or `metrics` on `rows`) are rejected rather than ignored. Every query targets exactly one `event` defined by the active schema.

### Limits and defaults

| Setting | Default | Notes |
| --- | --- | --- |
| `metrics` per query | max 12 | Non-empty for `summary`, `timeseries`, `breakdown` |
| `group_by` | `timeseries` max 2; `breakdown` 1–3 | No duplicate fields; each must exist |
| `timeseries.limit` | `DANA_QUERY_MAX_ROWS` (1000) | Max rows; must be ≤ max |
| `breakdown.limit` | 100 (or max rows if smaller) | Max rows; must be ≤ max |
| `rows.limit` | 100 (or max raw rows if smaller) | Max `DANA_QUERY_MAX_RAW_ROWS` (200) |
| `rows.offset` | 0 | Number of newest rows to skip; 0–100,000. Rejected for every op except `rows`. |
| `rows.search` | `""` | Free-text term, trimmed, max 200 characters; only valid for `rows`. |
| `distribution.bins` | 20 | 1–100 |
| `rows.fields` | all fields, alphabetically | Max 50, unique existing fields |
| Scope scan cap | `DANA_QUERY_MAX_SCAN_ROWS` (250000) | Applied before execution |
| Query timeout | `DANA_QUERY_TIMEOUT` (15s) | Applies to the whole query |
| Range span | `DANA_QUERY_MAX_RANGE_DAYS` (366) | Calendar duration in days |

Before running a query, the server counts events matching `event + range + filters` (and `search` for `rows`). If the count exceeds the scan cap, it returns `422 query_scan_limit_exceeded` with `details.scanned` and `details.limit`; narrow the range, add filters/search, or delete old records. If the timeout expires, the response is `504 query_timeout`.

`rows`, `timeseries`, and `breakdown` rows are capped at `limit`; if more groups/rows exist beyond the returned page, `truncated` is `true` and extra rows are omitted. For `rows`, "beyond" means after applying `offset`. Timeseries/breakdown rows are ordered by bucket (ascending) and then group fields (SQLite ordering); `rows` are ordered by `occurred_at DESC, event_id DESC`, so `offset` pagination is stable for a fixed dataset. `meta.scanned` is always the total number of events in the scope, independent of `limit`/`offset`, which lets a data browser render "rows X–Y of N" and compute page counts.

## Metrics

A metric is `{"op": "...", "field": "...", "as": "alias"}`. `as` is optional; when omitted the alias is `count` for `count`, otherwise `<op>_<field>` (for example `p95_fps`). Aliases must match `^[a-z][a-z0-9_]{0,31}$` and be unique within a query. Missing optional fields are ignored by numeric aggregates (they do not become zero).

| `op` | Field type | Meaning |
| --- | --- | --- |
| `count` | none — omit `field` | Number of matching events |
| `count_distinct` | any scalar | Distinct non-null values of `field` |
| `sum`, `avg`, `min`, `max` | `number` or `integer` | SQL aggregate over non-null values |
| `p50`, `p90`, `p95`, `p99` | `number` or `integer` | Percentiles computed in Go; linear interpolation between closest ranks, same method as `distribution.stats` |

For an empty scope, `count` and `count_distinct` are `0`; other aggregates are `null`. Percentiles work in every operation that accepts metrics (`summary`, `timeseries`, `breakdown`).

## Filters

Each filter is `{"field": "...", "op": "...", "value": ...}`. At most 20 filters. Field names must exist in the event; filter values are checked for JSON type compatibility with the field but schema domain constraints (enum membership, numeric bounds, lengths) are not applied, so a filter for an excluded enum or out-of-range number is valid and simply matches nothing.

| `op` | Value | Field types | SQL behavior |
| --- | --- | --- | --- |
| `eq`, `ne` | one scalar | all | `=` / `!=` |
| `in`, `not_in` | non-empty array, max 100 items | all | `IN (...)` / `NOT IN (...)`; every item type-checked |
| `lt`, `lte`, `gt`, `gte` | one scalar | `number`, `integer`, `timestamp` | numeric/timestamp comparison; timestamps normalized UTC |
| `contains` | string | `string` | Case-sensitive substring (`instr > 0`) |

SQL null semantics apply: a missing optional field does not match `eq`, `ne`, `in`, `not_in`, or range comparisons. For example, `platform ne "windows"` excludes events with no `platform` field. Booleans are stored as JSON booleans and returned as booleans in group keys and rows.

Invalid examples: `lt` on a string or boolean field, `contains` on a number, `in` with an empty array, more than 100 `in` items, an integer filter value with a fraction, or a filter value of the wrong JSON type.

## Time buckets

`interval` must be one of:

| Interval | Bucket label | Start alignment |
| --- | --- | --- |
| `minute` | `YYYY-MM-DDTHH:MM:00Z` | Start of UTC minute |
| `hour` | `YYYY-MM-DDTHH:00:00Z` | Start of UTC hour |
| `day` | `YYYY-MM-DDT00:00:00Z` | Start of UTC day |
| `week` | `YYYY-MM-DDT00:00:00Z` | Monday 00:00 UTC of the ISO-style week (`weekday 0`, then `-6 days`) |
| `month` | `YYYY-MM-01T00:00:00Z` | First day of UTC month |

Only buckets with matching events appear (no zero-filled buckets). For `timeseries` with `group_by`, each bucket has one row per group combination seen. `group` is `{}` when no `group_by` is supplied. Values in `group` have the schema field type; a missing optional group field is `null`; booleans are real JSON booleans.

## Distribution

`distribution` takes a numeric schema field and `bins` (default 20, 1–100).

- Values that are absent are excluded. If none exist: `buckets: []`, `stats.count: 0`, and all other stats `null`.
- If all values are equal: one bucket `{lower: value, upper: value, count: n}`.
- Otherwise `bins` equal-width buckets cover `[min, max]`; boundaries are rounded to 6 decimal places in the response. The last bucket includes the maximum. Buckets with zero count are returned.
- `stats` contains `count`, `min`, `max`, `avg`, and `p50`, `p90`, `p95`, `p99`. Percentiles and averages are rounded to 6 decimals.

## Rows

`rows` returns bounded raw events for tables, drill-downs, and dana's built-in data browser. Selected `fields` are returned inside `data` in schema-normalized form; optional fields absent from a stored event are omitted from `data`. `event_id`, `device_id`, and `occurred_at` are always included. Omitting `fields` selects every field defined by the event. This is the only operation that exposes device IDs to dashboards; token holders are trusted with this data.

Pagination is `limit` + `offset`. Example: `{"op":"rows","event":"fps_sample","range":{"all":true},"fields":["fps","platform"],"limit":25,"offset":25}` returns rows 26–50 newest-first; `meta.offset` is 25, `meta.limit` is 25, `meta.all` is true, and `truncated` tells whether a further page exists. The built-in data browser at `/d/{dashboard_id}/data/{event_type}` uses exactly this query with a 25-row page size; set `DANA_QUERY_MAX_RAW_ROWS` to at least 25 if you change defaults.

### Search (`search`, rows only)

`rows` accepts an optional `search` string (trimmed, up to 200 characters). It performs a **case-insensitive substring match** (ASCII folding via SQLite `LIKE`) across:

- `device_id` and `event_id`, and
- every field value defined by the event's active schema: strings, numbers/integers, timestamps (canonical stored form), and booleans matched as the literal words `true` and `false`.

Details:

- The search term is matched literally for LIKE metacharacters: `%`, `_`, and `\` are escaped. Searching `%` does not match everything.
- Field **names** and the event type name are not searched; only values plus the two ID columns. Missing optional fields cannot match.
- Search combines with filters, range, limit, and offset. `meta.scanned` is the count of records matching the search scope, so pagination and totals describe the filtered set.
- `search` is rejected with `422 invalid_query` for `summary`, `timeseries`, `distribution`, and `breakdown` (only `rows` supports it), and terms longer than 200 characters are rejected.
- The built-in data browser's search field applies this parameter on Enter and clears it when emptied.

Example: `{"op":"rows","event":"fps_sample","range":{"all":true},"search":"macos","fields":["fps","platform"],"limit":25}`.

## Deleting events

`POST /v1/dashboard/events/delete` permanently deletes one or more records of a single event type. It requires the dashboard token and an active application.

```json
{
  "event": "fps_sample",
  "ids": ["evt_1a13f8a1800d2022cd2598afdd2db053"]
}
```

Response `200`:

```json
{ "event": "fps_sample", "requested": 1, "deleted": 1 }
```

Rules and errors:

- `event` must be an event type in the **active** schema. Unknown or removed types return `422 invalid_request` (`details.field: "event"`).
- `ids` must be a non-empty array of 1–100 unique server event IDs matching `^evt_[a-f0-9]{1,64}$`. Invalid, duplicate, empty, or oversized lists return `422 invalid_request` with `details.field: "ids"`.
- Deletion only matches records where `app_id` = the token's application, `type` = `event`, and `id` ∈ `ids`. IDs from another application or event type are ignored, so `deleted` can be smaller than `requested` (including `0` for an already-deleted or foreign ID).
- Success `200` with `deleted`; missing/rotated token `401 invalid_read_token`; disabled app `403 app_disabled`; no schema `409 schema_not_published`; malformed JSON or unknown fields `400 invalid_json`.
- Deletion is immediate and irreversible. There is no soft-delete or audit row retained. The built-in data browser only deletes one row at a time through a confirmation dialog (Cancel does nothing; Delete permanently calls this endpoint with the single row's id). API clients using this endpoint directly are responsible for their own confirmation UX.
- After deletion the record no longer appears in `rows`, searches, summaries, or dashboard queries. Schema revisions and purge audit stay unchanged.

SDK: `dana.deleteEvents({ event, ids, signal? })` → `Promise<{event, requested, deleted}>`. The data browser deletes a single ID per call; batch up to 100 IDs is supported by the API for scripted use.

## Response envelope

```json
{
  "op": "summary",
  "schema_revision": 2,
  "meta": {
    "from": "2026-12-24T00:00:00.000000000Z",
    "to": "2026-12-31T00:00:00.000000000Z",
    "scanned": 3
  },
  "data": {
    "values": {
      "count": 3,
      "avg_fps": 53.9,
      "p95_fps": 60.93,
      "p99_fps": 61.146
    }
  }
}
```

`meta.scanned` is the number of events in the scope (after event, range, and filters). `meta.limit` is present for `timeseries`, `breakdown`, and `rows` (effective limit, including defaults). `meta.offset` is present for `rows` when non-zero (`offset: 0` is omitted). `meta.interval` is present for `timeseries`. `meta.all: true` is present when the query used `range.all`; `meta.from` and `meta.to` are then omitted.

Grouped example:

```json
{
  "op": "timeseries",
  "schema_revision": 2,
  "meta": {
    "from": "2026-12-20T00:00:00.000000000Z",
    "to": "2026-12-31T00:00:00.000000000Z",
    "scanned": 3,
    "limit": 1000,
    "interval": "day"
  },
  "data": {
    "rows": [
      {
        "bucket": "2026-12-25T00:00:00Z",
        "group": { "platform": "macos" },
        "values": { "avg_fps": 42, "count": 1, "p95_fps": 42 }
      }
    ],
    "truncated": false
  }
}
```

## SDK mapping (`@dana/dashboard`)

```js
import { dana, useDanaQuery } from "@dana/dashboard";

const summary = await dana.summary({
  event: "fps_sample",
  metrics: [{ op: "avg", field: "fps", as: "avg_fps" }, { op: "count", as: "samples" }],
  range: { from: new Date(Date.now() - 7 * 86400000), to: new Date() },
  filters: [{ field: "platform", op: "eq", value: "windows" }],
});
// summary = { values, meta, schema_revision }, optionally pass signal for cancellation.

const series = await dana.timeseries({
  event: "fps_sample",
  metrics: [{ op: "avg", field: "fps", as: "avg_fps" }, { op: "p95", field: "fps", as: "p95_fps" }],
  interval: "hour",
  range: { from: "2026-12-23T00:00:00Z" },
});
// series = { rows, truncated, meta, schema_revision }
```

SDK methods and option names use camelCase and map to the snake_case wire format:

| Method | Options | Returns (merged `data + meta + schema_revision`) |
| --- | --- | --- |
| `dana.summary` | `event, metrics, range?, filters?, signal?` | `{ values, meta, schema_revision }` |
| `dana.timeseries` | `event, metrics, interval, groupBy?, limit?, range?, filters?, signal?` | `{ rows, truncated, meta, schema_revision }` |
| `dana.breakdown` | `event, metrics, groupBy, limit?, range?, filters?, signal?` | `{ rows, truncated, meta, schema_revision }` |
| `dana.distribution` | `event, field, bins?, range?, filters?, signal?` | `{ buckets, stats, meta, schema_revision }` |
| `dana.rows` | `event, fields?, limit?, offset?, search?, range?, filters?, signal?` | `{ rows, truncated, meta, schema_revision }` |
| `dana.schema` | `signal?` | `{ revision, schema, app }` |
| `dana.deleteEvents` | `event, ids, signal?` | `{ event, requested, deleted }` |
| `dana.query` | raw snake_case request object, `signal?` | Full `{ op, schema_revision, meta, data }` envelope |

`range` accepts `{ from?, to? }`, `Date` values in `range.from`/`range.to`, or `{ all: true }` for all-time queries; filter `Date` values are serialized to ISO strings by the SDK. `rows` passes `search` only when non-empty and `offset` as a page cursor. `deleteEvents` sends `POST /v1/dashboard/events/delete` with the dashboard token. Failures throw `DanaError` with `status`, `code`, `message`, and `details` (for example `invalid_query`, `query_scan_limit_exceeded`, `query_timeout`, `missing_token`).

Query errors on dashboards usually mean the dashboard references a field or event that a newer schema removed. Update the dashboard HTML and republish it, or adjust the metrics/filters. The built-in per-event-type data browsers live at `/d/{dashboard_id}/data/{event_type}`, are reachable directly from the header, and are maintained automatically (including search and delete); they do not depend on custom dashboard query code.
