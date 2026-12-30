# Admin API (master key)

All admin endpoints require:

```
Authorization: Bearer <DANA_MASTER_KEY>
```

The master key is a deployment secret supplied by the environment. It is never stored in SQLite or returned by an endpoint. Admin endpoints are server-to-server: no CORS is enabled.

Base URL: `{DANA_URL}`. All request and response bodies are JSON. Unknown JSON fields and trailing data are rejected with `400 invalid_json`.

## Error envelope

```json
{
  "error": {
    "code": "revision_conflict",
    "message": "schema revision conflict: current revision is 2",
    "details": { "current_revision": 2 }
  }
}
```

`details` is omitted when empty. Common statuses: `400` malformed JSON, `401` bad/missing master key, `404` unknown application, `409` revision conflict or breaking confirmation required, `413` size limit, `422` semantic validation, `500` internal error.

## Applications

### Create an application

`POST /v1/admin/apps`

```json
{ "name": "Aurora Runner" }
```

`name` is required, trimmed, 1–100 characters. Response `201`:

```json
{
  "app": {
    "id": "app_202b92c5a6a753196c0a",
    "name": "Aurora Runner",
    "public_key": "dpk_Pr3gyfrw2YdXnzs35q-GaRUEAE8_bjF4",
    "status": "active",
    "schema_revision": 0,
    "created_at": "2026-12-30T11:41:31.135938520Z",
    "updated_at": "2026-12-30T11:41:31.135938520Z",
    "dashboard": null
  }
}
```

Embed `public_key` in the game/application. It is a soft secret for ingestion and schema reads only. After a dashboard is published, `dashboard` is `{"id","version","path","updated_at"}`. It never contains a read token.

### Other application endpoints

| Method and path | Body | Result |
| --- | --- | --- |
| `GET /v1/admin/apps` | — | `{"apps":[...]}` ordered by creation time |
| `GET /v1/admin/apps/{app_id}` | — | `{"app":{...}}` |
| `PATCH /v1/admin/apps/{app_id}` | `{"name"?:string,"status"?:"active"\|"disabled"}` | `{"app":{...}}` |
| `POST /v1/admin/apps/{app_id}/public-key/rotate` | none | `{"app":{...}}` with a new `public_key`; the old key stops working immediately |
| `GET /v1/admin/apps/{app_id}/schema` | — | `{"revision":n,"schema":{...}\|null}` |
| `POST /v1/admin/apps/{app_id}/dashboard/rotate-token` | none | New read token and sharing URL; the previous token stops working immediately |

A disabled application rejects public ingestion and dashboard queries with `403 app_disabled`; admin management still works.

## Schemas

The schema document format is defined in `/docs/schemas.md`. A new application starts at `schema_revision: 0` with no schema. Preview or apply the first schema with `base_revision: 0`.

### Preview a schema change

`POST /v1/admin/apps/{app_id}/schema/preview`

```json
{
  "base_revision": 1,
  "schema": {
    "events": {
      "fps_sample": {
        "display_name": "FPS sample",
        "fields": {
          "fps": { "type": "number", "required": true, "min": 0, "max": 1000 },
          "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux"] }
        }
      }
    }
  }
}
```

Preview never mutates anything. It checks `base_revision` against the current revision and scans existing events to compute exact retention counts. Response `200`:

```json
{
  "base_revision": 1,
  "next_revision": 2,
  "breaking": true,
  "events": {
    "fps_sample": {
      "change": "breaking",
      "changes": [
        {
          "field": "level",
          "change": "field_removed",
          "breaking": true,
          "detail": "field removed; payloads containing it are rejected"
        }
      ],
      "events_kept": 1,
      "events_purged": 2
    },
    "puzzle_solved": {
      "change": "compatible",
      "changes": [],
      "events_kept": 2,
      "events_purged": 0
    }
  },
  "events_kept": 3,
  "events_purged": 2
}
```

- `events.{type}.change` is `added`, `compatible`, `breaking`, or `removed`.
- `changes[]` lists field-level validation differences (`field_added`, `field_removed`, `required_added`, `type_changed`, `enum_narrowed`, `max_tightened`, `min_length_added`, …). Each entry has `field`, `change`, `breaking`, `detail`.
- Counts are per event type and total, across every event of the application. New event types have zero counts. An event type present in stored data but in neither schema is treated as removed.

Errors: `404 app_not_found`, `409 revision_conflict` with `details.current_revision`, `422 invalid_schema` with `details.issues` (`path`, `message`), `413 payload_too_large`.

### Apply a schema change

`PUT /v1/admin/apps/{app_id}/schema`

Same body as preview, plus optional confirmation:

```json
{
  "base_revision": 1,
  "schema": { "events": { "...": {} } },
  "allow_breaking": true
}
```

`allow_breaking` is only needed when the change is breaking. Response `200`:

```json
{
  "revision": 2,
  "breaking": true,
  "schema": { "events": { "...": {} } },
  "events": { "fps_sample": { "change": "breaking", "changes": [...], "events_kept": 1, "events_purged": 2 } },
  "events_kept": 3,
  "events_purged": 2
}
```

Applying is atomic: one SQLite transaction stores the new revision, repoints the application, deletes every event that fails validation under the new schema, and records counts. Events that still validate are kept. There is no partial purge. If validation or confirmation fails, everything rolls back.

If `breaking` is true and `allow_breaking` is absent or false, the response is `409 breaking_change_requires_confirmation`; `error.details` is the complete preview object so a caller can show what would be deleted and retry with confirmation. A stale `base_revision` returns `409 revision_conflict`. Every apply — even an identical schema — creates a new revision.

See `/docs/schemas.md` for the compatibility table and purge rules.

## Dashboards

Each application has one dashboard. Revisions are stored as new versions.

`dashboard.path` (`/d/{dashboard_id}`) is the default **main dashboard** page. dana serves this URL with a system header built into the host shell and embeds the uploaded HTML document at `/d/{dashboard_id}/frame#k=<read token>`. The header always shows the application branding (app initial + app name, linking to the default dashboard), a **Dashboard** item, **one direct item per schema event type** labeled by the schema's optional `display_name` or the raw event type key when absent (e.g. `FPS Sample`, `Session Complete`; scrollable horizontally if numerous), the schema revision, and the **light/dark mode toggle**. Each event-type item opens the built-in data browser at `/d/{dashboard_id}/data/{event_type}` using the raw key in the URL; `/d/{dashboard_id}/data` opens the first type. Those browsers provide all-time raw records with header filters, pagination, search, and per-row delete; the browser title and human-facing labels use `display_name`, while the eyebrow shows the raw event type key. There is no event-type selector inside a data browser—switch types from the header. The uploaded dashboard is the default page and needs no header, theme toggle, navigation, or data-browser code. The dashboard token authorises reading and permanently deleting raw events for its own application via `/v1/dashboard/events/delete`; treat sharing links as sensitive capabilities. All routes keep the token in the URL fragment (`#k=`) and never expose it to the server.

### Publish or update a dashboard

`PUT /v1/admin/apps/{app_id}/dashboard`

```json
{
  "html": "<!doctype html><html>...</html>",
  "rotate_token": false
}
```

- `html` is required and must be at most `DANA_MAX_DASHBOARD_BYTES` (default 1,048,576 bytes). It is a complete single-file HTML document using the contract in `/docs/dashboard.md`.
- First publish creates the dashboard and a read token. Response `201`.
- Updating increments `version` and keeps the existing sharing URL/token unless `rotate_token` is true.
- The raw token and URL are returned only when a token is created or rotated. Only a SHA-256 hash is stored, so a lost link cannot be recovered; rotate the token instead.

Response (`201` on first publish, `200` otherwise):

```json
{
  "dashboard": {
    "id": "dsh_640078e6726a3254048dd9ed",
    "version": 1,
    "path": "/d/dsh_640078e6726a3254048dd9ed",
    "updated_at": "2026-12-30T11:42:04.770921910Z",
    "token": "drd_NJK36Kh9qNJanzdZFuA0d7jD9ji1iXyzCthzR3lQW-U",
    "url": "/d/dsh_640078e6726a3254048dd9ed#k=drd_NJK36Kh9qNJanzdZFuA0d7jD9ji1iXyzCthzR3lQW-U"
  }
}
```

If `DANA_PUBLIC_URL` is configured, `url` is absolute; otherwise it is a path. When an update does not rotate the token, `token` and `url` are omitted.

Errors: `404 app_not_found`, `413 payload_too_large`, `422 invalid_dashboard` (empty HTML).

### Rotate the dashboard read token

`POST /v1/admin/apps/{app_id}/dashboard/rotate-token` (no body)

Response `200` with the same dashboard shape, including the new `token` and `url` with `#k=`. The previous token is invalidated immediately. Returns `404 dashboard_not_found` if no dashboard has been published.

### Read-token scope

The dashboard read token can call only `POST /v1/query` and `GET /v1/dashboard/schema` for its application. It cannot administer or ingest.

## Request size limits

| Area | Limit | Environment variable |
| --- | --- | --- |
| Application metadata requests | 16 KiB wire body | fixed |
| Schema document (decoded JSON) | 262,144 bytes | `DANA_MAX_SCHEMA_BYTES` |
| Dashboard HTML (decoded bytes) | 1,048,576 bytes | `DANA_MAX_DASHBOARD_BYTES` |
| Query request | 64 KiB wire body | fixed |

Upload bodies allow JSON escaping overhead on the wire, then enforce the decoded limit.
