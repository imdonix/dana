# Game walkthrough: from application to breaking schema change

This end-to-end example configures FPS, achievement, puzzle, and quest analytics for a game, ingests sample data, publishes the starter dashboard, queries it, then applies a breaking schema change and shows where events are purged and how old clients are alerted.

Requires `curl` and `jq`. Use a running dana instance. The examples omit `occurred_at` so dana stamps events with the current server time and they appear in the starter dashboard's default 7-day range. Set timestamps explicitly if you replay historical data.

```bash
export DANA_URL="http://localhost:8080"
export DANA_MASTER_KEY="<deployment master key>"
```

For this walkthrough the deployment was started with a master key such as `openssl rand -base64 48`. Never put that key in a game or dashboard.

## 1. Create the application

```bash
curl -sS -X POST "$DANA_URL/v1/admin/apps" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name":"Aurora Runner"}' | tee app.json | jq

export APP_ID=$(jq -r '.app.id' app.json)
export PUBLIC_KEY=$(jq -r '.app.public_key' app.json)
```

`APP_ID` is `app_...`; `PUBLIC_KEY` is `dpk_...` and is embedded in the game. `schema_revision` starts at `0`.

## 2. Publish the game schema

Save the following as `game-schema.json`. It defines four flat event types:

```json
{
  "events": {
    "fps_sample": {
      "display_name": "FPS sample",
      "description": "A sampled frame rate from a running game session.",
      "fields": {
        "fps": { "type": "number", "required": true, "min": 0, "max": 1000, "unit": "fps" },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "ios", "android"] },
        "level": { "type": "string", "max_length": 64, "description": "Optional level or scene identifier." }
      }
    },
    "achievement_unlocked": {
      "display_name": "Achievement unlocked",
      "description": "A player unlocked an achievement.",
      "fields": {
        "achievement_id": { "type": "string", "required": true, "max_length": 64 },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "ios", "android"] },
        "rarity": { "type": "string", "enum": ["common", "rare", "epic", "legendary"] }
      }
    },
    "puzzle_solved": {
      "display_name": "Puzzle solved",
      "description": "A puzzle was completed.",
      "fields": {
        "puzzle_id": { "type": "string", "required": true, "max_length": 64 },
        "duration_ms": { "type": "integer", "required": true, "min": 0, "unit": "ms" },
        "hints_used": { "type": "integer", "min": 0, "max": 20 },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "ios", "android"] }
      }
    },
    "quest_solved": {
      "display_name": "Quest solved",
      "description": "A quest was completed.",
      "fields": {
        "quest_id": { "type": "string", "required": true, "max_length": 64 },
        "quests_completed": { "type": "integer", "required": true, "min": 1, "unit": "quests" },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "ios", "android"] }
      }
    }
  }
}
```

Build one request file and preview it before applying:

```bash
jq -n --slurpfile schema game-schema.json '{base_revision: 0, schema: $schema[0]}' > schema-v1.json

curl -sS -X POST "$DANA_URL/v1/admin/apps/$APP_ID/schema/preview" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @schema-v1.json | jq
```

Preview returns `base_revision: 0`, `next_revision: 1`, `breaking: false`, and each event type as `"change": "added"` with zero counts. Apply it:

```bash
curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/schema" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @schema-v1.json |
  tee schema-applied.json | jq '{revision, breaking, events_kept, events_purged}'
```

Result: `revision: 1`. The game now validates events against revision 1.

## 3. Ingest events with the public key

Save `ingest.json`. It contains eleven events from three devices across three platforms. Every event carries `device_id`; optional fields are omitted when absent. Notice that three `fps_sample` events include `level` and two do not.

```json
{
  "events": [
    { "id": "evt-fps-1", "type": "fps_sample", "device_id": "device-a", "data": { "fps": 58.5, "platform": "windows", "level": "citadel" } },
    { "id": "evt-fps-2", "type": "fps_sample", "device_id": "device-b", "data": { "fps": 44.0, "platform": "macos", "level": "frostvault" } },
    { "id": "evt-fps-3", "type": "fps_sample", "device_id": "device-a", "data": { "fps": 61.2, "platform": "windows" } },
    { "id": "evt-puz-1", "type": "puzzle_solved", "device_id": "device-a", "data": { "puzzle_id": "bridge", "duration_ms": 134000, "hints_used": 2, "platform": "windows" } },
    { "id": "evt-ach-1", "type": "achievement_unlocked", "device_id": "device-a", "data": { "achievement_id": "first_spark", "platform": "windows", "rarity": "common" } },
    { "id": "evt-que-1", "type": "quest_solved", "device_id": "device-a", "data": { "quest_id": "ascent", "quests_completed": 3, "platform": "windows" } },
    { "id": "evt-fps-4", "type": "fps_sample", "device_id": "device-c", "data": { "fps": 39.8, "platform": "linux", "level": "citadel" } },
    { "id": "evt-fps-5", "type": "fps_sample", "device_id": "device-b", "data": { "fps": 57.4, "platform": "macos" } },
    { "id": "evt-puz-2", "type": "puzzle_solved", "device_id": "device-c", "data": { "puzzle_id": "lantern", "duration_ms": 92000, "platform": "linux" } },
    { "id": "evt-ach-2", "type": "achievement_unlocked", "device_id": "device-b", "data": { "achievement_id": "no_hints", "platform": "macos", "rarity": "epic" } },
    { "id": "evt-que-2", "type": "quest_solved", "device_id": "device-b", "data": { "quest_id": "ascent", "quests_completed": 1, "platform": "macos" } }
  ]
}
```

```bash
curl -sS -X POST "$DANA_URL/v1/ingest" \
  -H "Authorization: Bearer $PUBLIC_KEY" \
  -H "Content-Type: application/json" -d @ingest.json |
  tee ingest-result.json | jq '{schema_revision, accepted, rejected, results: [.results[] | {index, status, code}]}'
```

Expected: `schema_revision: 1`, `accepted: 11`, `rejected: 0`. The game keeps `device_id` and event ids stable on retries; sending `evt-fps-1` again returns `"duplicate": true` and does not double-store.

A client that wants to notice schema drift can also call:

```bash
curl -sS "$DANA_URL/v1/schema" -H "Authorization: Bearer $PUBLIC_KEY" | jq '{revision, events: (.schema.events | keys)}'
```

## 4. Fetch, customize, and publish the dashboard

Fetch the working starter HTML (it uses the schema from this walkthrough) and upload it as a JSON string:

```bash
curl -sS "$DANA_URL/docs/examples/dashboard.html" -o dashboard.html
jq -Rs '{html: .}' dashboard.html > dashboard-publish.json

curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/dashboard" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @dashboard-publish.json |
  tee dashboard.json | jq '{id: .dashboard.id, version: .dashboard.version, url: .dashboard.url}'

export DASHBOARD_URL=$(jq -r '.dashboard.url' dashboard.json)
export READ_TOKEN=$(jq -r '.dashboard.token' dashboard.json)
```

If `DANA_PUBLIC_URL` was not configured, `DASHBOARD_URL` is a path such as `/d/dsh_...#k=drd_...`; open `$DANA_URL$DASHBOARD_URL`. The `#k=...` fragment holds the dashboard token. The main dashboard is the default page. Dana wraps it in its host shell: the system header at the top always shows the **application branding** (`Aurora Runner`, linking back to the default dashboard), **Dashboard** (active by default), **one item per event type using its schema `display_name`** (`Achievement unlocked`, `FPS sample`, `Puzzle solved`, `Quest solved` for this walkthrough), and the **light/dark mode toggle**. Each item links to the raw-key URL `$DANA_URL/d/$DASHBOARD_ID/data/<event_type>#k=$READ_TOKEN`. The uploaded starter has no header or theme toggle of its own; its platform/range controls sit in a content toolbar. No dashboard code is needed for that header or those browsers.

The starter shows the headline metrics, FPS over time (average and P95), platform mix, FPS distribution, and recent puzzle solves, in an Apple-inspired glass interface with light/dark themes and platform/time-range controls.

### Try the built-in data browsers

Click the `fps_sample` item in the header (or navigate directly to `$DANA_URL/d/<dashboard_id>/data/fps_sample#k=$READ_TOKEN`):

- The header stays fixed (app branding, Dashboard, event-type items by display name, theme toggle); there is no event-type selector in the browser itself—switch types from the header. The page title is the display name (`FPS sample`), and the eyebrow shows the raw key plus revision (`Data browser · fps_sample · schema revision 1`).
- Columns are `occurred_at`, `device_id`, each schema field alphabetically (for this walkthrough's `fps_sample`: `fps`, `level`, `platform`; the complete E2E example additionally has `frame_drop` and `gpu_tier`), `event_id`, and `actions`. Missing optional fields render as `—`; booleans render as badges; payload-free events (the complete example's `health_ping`) show only metadata, record id, and the Delete action.
- Rows are raw records newest-first, 25 per page by default (choose 10/25/50/100 in the footer), across **all stored events** (not just the last 7 days). First/Previous/Next/Last page through records; the summary reads like `Rows 1–5 of 5 · page 1 of 1` for this walkthrough's FPS records (the larger E2E example's 116 FPS events span five pages). The toolbar has the **Search records…** field, **Filter**, and **Refresh**; every payload column header also has a filter icon, and the theme toggle is in the system header.
- **Search:** type `device-a` or `citadel` into the search field and press Enter. Matching is a case-insensitive substring across `device_id`, `event_id`, and every schema field value (booleans match `true`/`false`; `%` and `_` are literal). Totals and pagination update to the matching set; clear the field (×) to restore all rows. For the five walkthrough FPS records, `device-a` matches `fps-1` and `fps-3`, and `citadel` matches the two levels named `citadel` (2 rows each).
- **Delete:** each row has a delete icon action in the final `actions` column. Clicking it opens a confirmation dialog naming the event type display name and raw event id; **Cancel** changes nothing, **Delete permanently** removes that record through `POST /v1/dashboard/events/delete`, refreshes the table, and decreases the total. Deletion cannot be undone. The dashboard token in the sharing link can delete events for this application, so treat the link as a sensitive capability.
- Switching between header links and event types keeps `#k=...` in the browser URL. The application name in the header also returns to the default dashboard. Without a token, the data browser shows a read-token error panel; the default dashboard still loads in its frame and its own queries show `missing_token` errors.

Before publishing your own generated dashboard, re-read `/docs/dashboard.md`. The starter is a template: keep the import map and CSS link, replace queries and components, keep loading/error/empty states, and never embed the master key or public key.

## 5. Verify queries with the read token

The SDK uses the same endpoints. A manual check:

```bash
curl -sS -X POST "$DANA_URL/v1/query" \
  -H "Authorization: Bearer $READ_TOKEN" \
  -H "Content-Type: application/json" -d '{
    "op": "summary",
    "event": "fps_sample",
    "metrics": [
      { "op": "count", "as": "samples" },
      { "op": "avg", "field": "fps", "as": "avg_fps" },
      { "op": "p95", "field": "fps", "as": "p95_fps" }
    ]
  }' | jq '.data.values'
```

With the sample data and default 7-day range, `samples` is 5, `avg_fps` is 52.18, and `p95_fps` is 60.66. Now platform counts and a quest aggregate:

```bash
curl -sS -X POST "$DANA_URL/v1/query" \
  -H "Authorization: Bearer $READ_TOKEN" \
  -H "Content-Type: application/json" -d '{
    "op": "breakdown",
    "event": "fps_sample",
    "group_by": ["platform"],
    "metrics": [{ "op": "count" }]
  }' | jq '.data.rows'

curl -sS -X POST "$DANA_URL/v1/query" \
  -H "Authorization: Bearer $READ_TOKEN" \
  -H "Content-Type: application/json" -d '{
    "op": "summary",
    "event": "quest_solved",
    "metrics": [
      { "op": "sum", "field": "quests_completed", "as": "quests_completed" },
      { "op": "count", "as": "quest_events" }
    ]
  }' | jq '.data.values'
```

Verification of auth boundaries: the same query with the master key or public key returns `401 invalid_read_token`; the public key cannot call admin endpoints; the master key cannot ingest.

## 6. Apply a breaking change: remove the optional `level` field

A game team decides level names are no longer needed. Build a revision 2 schema without `fps_sample.fields.level`:

```bash
jq 'del(.events.fps_sample.fields.level)' game-schema.json > game-schema-v2.json
jq -n --slurpfile schema game-schema-v2.json '{base_revision: 1, schema: $schema[0]}' > schema-v2.json

curl -sS -X POST "$DANA_URL/v1/admin/apps/$APP_ID/schema/preview" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @schema-v2.json | jq
```

Expected preview highlights:

- `breaking: true`, `base_revision: 1`, `next_revision: 2`.
- `fps_sample`: `change: "breaking"`, a field change `{ "field": "level", "change": "field_removed", "breaking": true, ... }`, `events_kept: 2`, `events_purged: 3`. The three events with `level` no longer validate (unknown field) and will be deleted; the two events that omitted `level` still validate and stay.
- `achievement_unlocked`, `puzzle_solved`, `quest_solved`: `change: "compatible"`, every event kept.
- Totals: `events_kept: 8`, `events_purged: 3`.

Try applying without confirmation:

```bash
curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/schema" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @schema-v2.json |
  jq '{code: .error.code, breaking: .error.details.breaking, kept: .error.details.events_kept, purged: .error.details.events_purged}'
```

This returns `409` with `error.code: "breaking_change_requires_confirmation"` and the full preview in `error.details`; nothing is deleted. Confirm:

```bash
jq '. + {allow_breaking: true}' schema-v2.json > schema-v2-confirm.json

curl -sS -X PUT "$DANA_URL/v1/admin/apps/$APP_ID/schema" \
  -H "Authorization: Bearer $DANA_MASTER_KEY" \
  -H "Content-Type: application/json" -d @schema-v2-confirm.json |
  jq '{revision, breaking, events_kept, events_purged}'
```

Expected: `revision: 2`, `breaking: true`, `events_kept: 8`, `events_purged: 3`. The dashboard's average FPS and platform mix now use the two remaining FPS events. Existing FPS events without `level` remain under their original `schema_revision`, but conform to revision 2.

The built-in data browsers follow the new schema automatically: the header still has a direct `FPS sample` item (raw path `/data/fps_sample`), and its browser now shows only `occurred_at`, `device_id`, `fps`, `platform`, `event_id`, and `actions` columns (the `level` column is gone) with the purged rows removed and totals recomputed. Search and Delete use the revision 2 records. If the change had removed an entire event type, that item would disappear from the header and its old data-browser URL would show an **Event type not found** state — no dashboard HTML change is needed for the built-in browser. The dashboard token can delete records; rotate the token if a link leaks.

### What an old game client sees

Suppose a build still sends the revision 1 shape with `level`:

```bash
curl -sS -X POST "$DANA_URL/v1/ingest" \
  -H "Authorization: Bearer $PUBLIC_KEY" \
  -H "Content-Type: application/json" -d '{
    "events": [{
      "type": "fps_sample",
      "device_id": "device-old-build",
      "data": { "fps": 55.0, "platform": "windows", "level": "citadel" }
    }]
  }' | jq '{schema_revision, accepted, rejected, result: .results[0]}'
```

Response summary: `schema_revision: 2`, `accepted: 0`, `rejected: 1`, and:

```json
{
  "index": 0,
  "status": "rejected",
  "code": "schema_outdated",
  "message": "event matches an older schema revision and is no longer accepted",
  "details": {
    "current_revision": 2,
    "issues": [{ "field": "data.level", "code": "unknown_field", "message": "field is not defined by the schema" }],
    "hint": "This payload matches an older schema revision. Update the client to the current schema."
  }
}
```

That structured rejection (plus `X-Dana-Schema-Revision: 2` on every ingest response, and `GET /v1/schema` for proactive checks) is the alert mechanism. The game client should stop sending `level`, check the active schema version, and show any player-facing update prompt it needs. Retrying the identical payload will keep failing.

If a whole event type is removed, old clients receive `event_type_removed`; if a payload fails revision 2 by ordinary invalid values and never matched an older revision, it is `schema_violation`.

## 7. Continue from here

- For a non-breaking change, add an optional field or widen a constraint and apply with only `base_revision`. Preview should show `breaking: false` and zero purges; no confirmation is needed.
- For a breaking change, always preview first and inspect purge counts; consider a dashboard update before or after the schema apply because removed fields can no longer be queried.
- To retire a leaked public key or sharing link, use `POST .../public-key/rotate` or `POST .../dashboard/rotate-token`.
- See `/docs/schemas.md`, `/docs/ingestion.md`, `/docs/dashboard.md`, and `/docs/querying.md` for the complete contracts.
