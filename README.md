# dana — donix analytics

**Self-hosted, schema-driven analytics for apps and games — one Docker command, one SQLite file, and dashboards you actually own.**

dana is a small analytics backend that you run yourself. Define the events your app sends, embed a public ingestion key in your client, and publish a single-file HTML dashboard. dana hosts it behind a clean, app-branded header with readable event navigation, light/dark mode, and a built-in data browser with search, filters, and delete.

No external database, queue, or cloud account required.

<p align="center">
  <img src="docs/assets/atlas-arcade-light.png" alt="The Atlas Arcade example dashboard in dana: app-branded header with readable event names, stat cards, charts, tables, and light/dark mode" width="900">
</p>
<p align="center"><sub>The included Atlas Arcade example dashboard. Dark mode: <a href="docs/assets/atlas-arcade-dark.png">docs/assets/atlas-arcade-dark.png</a>.</sub></p>

## What you get

- **A simple deployment** — one Docker container backed by a single SQLite file. Works on `linux/amd64` and `linux/arm64`.
- **Schema-first events** — describe event types and fields once, validate incoming data, and preview schema changes before applying them. Breaking changes require explicit confirmation and purge only nonconforming events.
- **Readable names for event types** — give any event type a `display_name` (for example `"FPS Sample"`) for the header and data browser while keeping its raw key (`fps_sample`) stable in APIs and URLs.
- **Beautiful single-file dashboards** — dashboards are plain HTML files using hosted React, Recharts, a glass-style UI kit, and a small data SDK. dana adds the header, navigation, theme toggle, and data browser for you.
- **A built-in data browser** — click any event type in the header to inspect raw records in a table with header filters, search, pagination, and confirm-before-delete.
- **Clear credentials** — a master key for administration, a public key for ingestion, and a shareable dashboard link token for reading and managing your data.

<p align="center">
  <img src="docs/assets/atlas-arcade-data-browser.png" alt="The built-in dana data browser: readable event navigation, search and filters, a records table with schema columns, and delete actions" width="900">
</p>
<p align="center"><sub>Every event type gets a built-in data browser automatically — no dashboard code required.</sub></p>

## Run with Docker

The only thing you need is Docker. This starts dana on port `8080` and keeps your data in a Docker volume named `dana-data`:

```bash
docker run --rm -p 8080:8080 \
  -e DANA_MASTER_KEY="$(openssl rand -base64 48)" \
  -v dana-data:/var/lib/dana \
  imdonix/dana:latest
```

Then open <http://localhost:8080> in your browser.

> The generated master key protects admin actions. For a long-running setup, replace the value with your own fixed secret of at least 32 characters and keep it safe. Your SQLite data stays in the `dana-data` volume between restarts.

## Documentation

Everything else lives in [`docs/`](docs/):

- **[Game walkthrough](docs/examples/game.md)** — create an app, publish a schema, send events, publish a dashboard, and query your data step by step.
- **[Schema reference](docs/schemas.md)** — event types, fields, constraints, `display_name`, and safe schema changes.
- **[Dashboard authoring](docs/dashboard.md)** — how single-file dashboards, the host header, the UI kit, and the SDK work.
- **[Querying](docs/querying.md)** — metrics, filters, search, pagination, and raw-record access.
- **[Admin API](docs/admin-api.md)** and **[Ingestion](docs/ingestion.md)** — complete HTTP references.
- **[Development & operations](docs/development.md)** — local builds, architecture, configuration, Docker image builds, Helm chart, and tests.
- **[Helm chart](deploy/helm/dana/README.md)** — deploy on Kubernetes.
- **[Agent docs index](docs/llms.txt)** — a machine-friendly guide index, also served by a running instance at `/llms.txt`.

## License

MIT — see [LICENSE](LICENSE).
