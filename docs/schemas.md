# Schema reference

A schema is one JSON document describing every event type an application accepts. Publishing or updating it through `/v1/admin/apps/{app_id}/schema` controls ingestion validation, client alerts, purge behavior, and which fields dashboard queries can use.

```json
{
  "events": {
    "<event_type>": {
      "display_name": "optional readable label shown in the header and data browser",
      "description": "optional text",
      "fields": {
        "<field_name>": { "type": "number", "required": true, "min": 0, "max": 1000, "unit": "fps" }
      }
    }
  }
}
```

No other keys are accepted at any level. Unknown keys produce `422 invalid_schema`.

Each event type accepts optional `display_name` (a human-readable label for navigation and the built-in data browser), `description`, and `fields`. The event type key is the stable identifier used by `POST /v1/ingest`, queries (`event`), SDK calls, and data-browser URLs; `display_name` only changes how the type is presented. If `display_name` is omitted or blank, dana falls back to the raw event key. Changing `display_name` does not affect payload validation or schema compatibility.

## Names and limits

| Item | Rule |
| --- | --- |
| Event type names, field names | `^[a-z][a-z0-9_]{0,63}$` |
| Event types per schema | 1–100 |
| Fields per event | 0–100 (`"fields": {}` is valid) |
| `events` | required object with at least one event |
| `fields` | required object; may be empty |
| Enum values | 1–100 unique, non-empty strings, each at most 4,096 characters |
| Event `display_name` | optional; when present, non-blank and at most 80 characters |
| Event/field descriptions | at most 500 characters |
| Field `unit` | at most 32 characters |
| String lengths | 0–4,096 Unicode code points |
| Schema document | at most `DANA_MAX_SCHEMA_BYTES` (default 256 KiB) |

## Field types and constraints

| `type` | Valid JSON payload values | Allowed constraints |
| --- | --- | --- |
| `string` | JSON string | `enum`, `min_length`, `max_length` |
| `number` | Finite JSON number (integer or fractional) | `min`, `max` |
| `integer` | Whole-valued JSON number within ±9,007,199,254,740,991 | `min`, `max` (whole numbers in the safe range) |
| `boolean` | `true` or `false` | none |
| `timestamp` | RFC3339 string, for example `2026-12-30T12:00:00Z` or with an offset | none |

Every field also accepts `required` (boolean, default `false`), `description`, and `unit`. A field with no `required` flag must still satisfy its constraints when present. Constraints that do not belong to the field's type are rejected.

- `min <= max` and `min_length <= max_length`; `min_length`/`max_length` and enum value lengths are inclusive.
- If `enum` is present, the value must be one of its entries. `enum` on non-string fields is invalid.
- `integer` rejects fractional values such as `1.5` (`not_integer`) and values outside the safe integer range (`out_of_range`). Whole-valued forms such as `1000`, `1000.0`, and `1e3` are accepted and stored as integers.
- String lengths count Unicode code points, not bytes.
- Valid `timestamp` values are normalized for storage to fixed-width UTC: `YYYY-MM-DDTHH:MM:SS.fffffffffZ`. Query filter timestamp values are normalized the same way.
- `null` is never a valid field value. Omit optional fields instead.

## Payload rules

An event's `data` is a JSON object validated against its event definition:

- `data` is required and must be an object; `{}` is valid for an event with no required fields.
- Every key in `data` must be defined in `fields`. Unknown keys produce `unknown_field` issues and reject the event; dana never silently drops fields.
- Every required field must be present and valid.
- Optional fields may be omitted. They stay absent from stored JSON.
- Accepted payloads are stored canonically as flat JSON with canonical timestamp strings.
- Arrays and nested objects are not field types. Model list-like facts as repeated events (for example, one `achievement_unlocked` event per achievement).

## Example: game analytics schema

```json
{
  "events": {
    "fps_sample": {
      "display_name": "FPS sample",
      "description": "A sampled frame rate from a running game session.",
      "fields": {
        "fps": { "type": "number", "required": true, "min": 0, "max": 1000, "unit": "fps", "description": "Frames per second for this sample." },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "ios", "android"], "description": "Operating system the game runs on." },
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
        "duration_ms": { "type": "integer", "required": true, "min": 0, "unit": "ms", "description": "Time from puzzle start to completion." },
        "hints_used": { "type": "integer", "min": 0, "max": 20, "description": "Number of in-game hints consumed." },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "android", "ios"] }
      }
    },
    "quest_solved": {
      "display_name": "Quest solved",
      "description": "A quest was completed.",
      "fields": {
        "quest_id": { "type": "string", "required": true, "max_length": 64 },
        "quests_completed": { "type": "integer", "required": true, "min": 1, "unit": "quests", "description": "Total quests the player has completed including this one." },
        "platform": { "type": "string", "required": true, "enum": ["windows", "macos", "linux", "android", "ios"] }
      }
    }
  }
}
```

## Compatibility classification

`POST .../schema/preview` classifies every event type as `added`, `compatible`, `breaking`, or `removed`. A change is **breaking** when some stored event or old-shape write accepted by the previous schema would be invalid under the proposed schema.

| Change | Classification |
| --- | --- |
| Event type added | `added`, not breaking |
| Event type removed | `removed`, breaking — all of its events are purged |
| Optional field added | compatible |
| Required field added | breaking |
| Field removed (required or optional) | breaking — old payloads containing it are rejected |
| `required: false → true` | breaking |
| `required: true → false` | compatible |
| Type `integer → number` | compatible (existing integer values remain valid numbers) |
| Type `number → integer` | breaking (fractional stored values are purged) |
| Any other type change | breaking |
| Constraint added (enum, min, max, min_length, max_length) | breaking |
| Constraint removed | compatible |
| Bound/limit loosened (lower min, higher max, shorter min_length, longer max_length) | compatible |
| Bound/limit tightened | breaking |
| Enum widened (old values are a subset of new) | compatible |
| Enum narrowed, or values removed even if others were also added | breaking |
| Description, display name, or unit changed | no effect on validation; not reported as a change |

Constraints are compared only when both schemas use compatible value shapes (numeric with numeric, string with string). A type change away from those shapes is breaking on its own.

Every reported field change has this shape:

```json
{ "field": "fps", "change": "max_tightened", "breaking": true, "detail": "upper bound lowered from 1000 to 240" }
```

Other change names include `field_added`, `field_removed`, `required_added`, `required_removed`, `type_changed`, `min_added`, `min_removed`, `min_tightened`, `min_loosened`, `max_added`, `max_removed`, `max_tightened`, `max_loosened`, `enum_added`, `enum_removed`, `enum_widened`, `enum_narrowed`, `min_length_*`, and `max_length_*`.

## Revisions, preview, and purge

- `GET /v1/admin/apps/{app_id}/schema` returns `{"revision": n, "schema": {...}|null}`.
- The first schema has `base_revision: 0`; each applied schema gets `next_revision = base_revision + 1`.
- Immutable schema snapshots are kept for audit and for classifying old-shape writes as `schema_outdated` / `event_type_removed`. Data purged from `events` is not recoverable.
- Preview scans all events of the application and reports `events_kept` and `events_purged` per event type plus totals. Preview does not mutate data. Under concurrent ingestion its counts are a consistent snapshot at that moment; apply is exact and serialized with ingestion.
- Apply always scans every stored event against the new schema. Events that fail validation are deleted in the same transaction as the new revision; events that pass remain. Apply reports actual counts.
- Existing events keep the `schema_revision` at which they were accepted; that is provenance, not a validity scope. Queries always use the active schema definition.

Examples of purge outcomes:

| Change | What happens to stored events |
| --- | --- |
| Remove optional `level` from `fps_sample` | Events whose payload contains `level` fail (`unknown_field`) and are purged. Events without `level` still validate and are kept. |
| Add required `gpu` to `fps_sample` | Every existing `fps_sample` lacks `gpu` and is purged. Other event types are unaffected. |
| Narrow `platform` enum by removing `linux` | `fps_sample` events on `linux` are purged; events on remaining platforms are kept. |
| Remove event type `legacy_ping` | Every `legacy_ping` event is purged. |
| Change `duration_ms` from `number` to `integer` | Fractional stored values are purged; whole values remain. |

Breaking updates require `"allow_breaking": true` on apply. Without it, apply returns `409 breaking_change_requires_confirmation` and deletes nothing.

## Effect on dashboards and built-in data browsers

Every schema revision updates the dashboard host header and built-in data browser automatically:

- The system header shows **one direct item per event type in the active schema**, labeled by its `display_name` when set or by the raw event type key otherwise, in alphabetical key order. Each link still points to the raw-key browser URL `/d/{dashboard_id}/data/{event_type}`. No dropdown is used and no dashboard HTML change is needed to add or remove an item.
- Built-in data browsers use the display name for the page title, search/filter labels, and delete confirmation while showing the raw event type key in the eyebrow and subtitle. There is no event-type selector inside a data browser: switch event types through the header items.
- Each `/d/{dashboard_id}/data/{event_type}` browser derives columns from the active schema. After a breaking apply, removed fields disappear as columns and purged rows disappear from the table and totals; removing an event type drops its header item, and its old browser URL shows an "Event type not found" state. Search and Delete operate on the post-purge records (search is a `rows` query over the current schema; delete calls `/v1/dashboard/events/delete` scoped to the event type).
- A custom dashboard whose own queries reference a removed field or event type gets `422 invalid_query` from the query API (shown by the SDK as a query error) until its HTML is updated. The built-in data browsers themselves remain usable.

## Alerting clients after a change

New writes are always validated against the active revision.

- If the event type no longer exists in the active schema but existed in an earlier revision, the event is rejected with `event_type_removed`.
- If the payload fails the active schema but validates against an earlier revision's definition of that event type, the event is rejected with `schema_outdated`, field-level `issues`, `current_revision`, and a `hint`.
- If it validates against neither active nor earlier definitions, it is `schema_violation`.
- Every ingest response includes `schema_revision` in the body and in `X-Dana-Schema-Revision`.
- `GET /v1/schema` (public key) returns the active revision and schema with an `ETag`; clients can compare at startup. See `/docs/ingestion.md`.

Because breaking apply deletes data immediately and scans all events, always preview first, keep schema documents focused, and schedule large purges deliberately. Requests are bounded by the server's HTTP timeout (120 seconds write timeout in the reference binary).
