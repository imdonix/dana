#!/usr/bin/env node
// dana end-to-end example app test.
//
// Spawns the compiled dana binary against a temporary SQLite database, then:
//   1. creates the "Atlas Arcade" example application with the master key,
//   2. publishes e2e/example/schema.json (every field type + constraint kind),
//   3. ingests e2e/example/client.mjs's dataset (all event types, all boundary/constraint cases),
//   4. publishes e2e/example/dashboard.html (every SDK query op + every @dana/ui component/state),
//   5. drives the dashboard in real Chromium via Playwright (themes, filters, ranges, states, controls, mobile, CSP, missing token),
//   6. applies a compatible then a breaking schema change, verifies exact purge counts and stale-client alerts,
//   7. verifies dashboard survival, token rotation, disable/enable, and public-key rotation.
//
// Run with `make e2e` (builds web + binary) or `node e2e/run.mjs` after a build.
// Requires a Chromium browser: Playwright's Chromium or Google Chrome
// (override with E2E_CHROME=/path/to/chrome). Set E2E_ARTIFACTS=<dir> to save screenshots.

import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import fsp from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { AtlasArcadeClient, buildDemoEvents } from "./example/client.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..");
const dashboardSourcePath = path.join(here, "example", "dashboard.html");
const schemaSourcePath = path.join(here, "example", "schema.json");
const binaryPath = process.env.DANA_BIN || path.join(repoRoot, "bin", "dana");
const artifactsDir = process.env.E2E_ARTIFACTS ? path.resolve(process.env.E2E_ARTIFACTS) : "";

const DAY = 86_400_000;
const HOUR = 3_600_000;
const PLATFORM_LABEL = { windows: "Windows", macos: "macOS", linux: "Linux", web: "Web", ios: "iOS", android: "Android" };
const RANGE_MS = { "24h": DAY, "7d": 7 * DAY, "30d": 30 * DAY };

let checks = 0;
let child = null;
let browser = null;
let tempDir = "";
let serverLog = "";

function check(condition, message) {
  checks++;
  if (!condition) throw new Error(`CHECK FAILED: ${message}`);
}

function section(title) {
  console.log(`\n── ${title}`);
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function screenshot(page, name) {
  if (!artifactsDir) return;
  await page.screenshot({ path: path.join(artifactsDir, name), fullPage: true });
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

async function launchBrowser() {
  const candidates = [process.env.E2E_CHROME, "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser"].filter(Boolean);
  const executablePath = candidates.find((candidate) => fs.existsSync(candidate));
  const options = { headless: true, args: ["--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage"] };
  if (executablePath) options.executablePath = executablePath;
  return chromium.launch(options);
}

function clean6(value) {
  if (value === null || value === undefined || Number.isNaN(value)) return null;
  return Math.round(value * 1e6) / 1e6;
}

function percentile(sorted, p) {
  if (sorted.length === 0) return null;
  if (sorted.length === 1) return clean6(sorted[0]);
  const pos = (sorted.length - 1) * p;
  const lo = Math.floor(pos);
  const hi = Math.ceil(pos);
  if (lo === hi) return clean6(sorted[lo]);
  const frac = pos - lo;
  return clean6(sorted[lo] + (sorted[hi] - sorted[lo]) * frac);
}

function sortedNumbers(values) {
  return [...values].sort((a, b) => a - b);
}

function within(event, from, to) {
  const t = Date.parse(event.occurred_at);
  return t >= from.getTime() && t < to.getTime();
}

function rangeFor(now, key) {
  return { from: new Date(now.getTime() - RANGE_MS[key]), to: now };
}

function wireRange(range) {
  return { from: range.from.toISOString(), to: range.to.toISOString() };
}

function canonicalTime(value) {
  const d = new Date(value);
  return `${d.toISOString().slice(0, 19)}.${String(d.getUTCMilliseconds()).padStart(3, "0")}000000Z`;
}

function offsetIso(date, offsetHours) {
  const shifted = new Date(date.getTime() + offsetHours * HOUR);
  const base = shifted.toISOString().slice(0, 19);
  const sign = offsetHours >= 0 ? "+" : "-";
  const abs = Math.abs(offsetHours);
  return `${base}${sign}${String(Math.trunc(abs)).padStart(2, "0")}:${String(Math.round((abs % 1) * 60)).padStart(2, "0")}`;
}

// Mirrors formatNumber in web/src/ui/index.tsx so UI assertions use identical ICU formatting.
function fmtNumber(value, options = {}) {
  if (value === null || value === undefined || Number.isNaN(value)) return "—";
  const maximumFractionDigits = options.maximumFractionDigits ?? (Number.isInteger(value) ? 0 : 1);
  return new Intl.NumberFormat("en-US", {
    notation: options.compact ? "compact" : "standard",
    maximumFractionDigits,
  }).format(value);
}

function fmtMoney(cents) {
  if (cents === null || cents === undefined) return "—";
  return new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(cents / 100);
}

function fpsValues(events, range, platform = "all") {
  return events
    .filter((e) => e.type === "fps_sample" && within(e, range.from, range.to) && (platform === "all" || e.data.platform === platform))
    .map((e) => e.data.fps);
}

function expectedFpsStats(events, range, platform = "all") {
  const values = sortedNumbers(fpsValues(events, range, platform));
  const count = values.length;
  const sum = values.reduce((a, b) => a + b, 0);
  return {
    count,
    sum,
    avg: count ? clean6(sum / count) : null,
    p50: percentile(values, 0.5),
    p95: percentile(values, 0.95),
    min: count ? values[0] : null,
    max: count ? values[count - 1] : null,
    platforms: new Set(
      events
        .filter((e) => e.type === "fps_sample" && within(e, range.from, range.to) && (platform === "all" || e.data.platform === platform))
        .map((e) => e.data.platform),
    ).size,
  };
}

function expectedSessions(events, range) {
  const list = events.filter((e) => e.type === "session_complete" && within(e, range.from, range.to));
  return {
    count: list.length,
    distinct: new Set(list.map((e) => e.data.session_id)).size,
    totalPlayMs: list.reduce((sum, e) => sum + e.data.duration_ms, 0),
  };
}

function expectedUSD(events, range) {
  const list = events.filter((e) => e.type === "purchase" && e.data.currency === "USD" && within(e, range.from, range.to));
  return { orders: list.length, cents: list.reduce((sum, e) => sum + e.data.price_cents, 0) };
}

function expectedFatal(events, range) {
  return events.filter((e) => e.type === "error_report" && e.data.fatal === true && within(e, range.from, range.to)).length;
}

function expectedDashboardStats(events, now, rangeKey, platform = "all") {
  const range = rangeFor(now, rangeKey);
  const fps = expectedFpsStats(events, range, platform);
  const sessions = expectedSessions(events, range);
  const usd = expectedUSD(events, range);
  return {
    fps,
    sessions,
    usd,
    fatal: expectedFatal(events, range),
    avgText: fmtNumber(fps.avg, { maximumFractionDigits: 1 }),
    p95Text: fmtNumber(fps.p95, { maximumFractionDigits: 1 }),
    sessionsText: fmtNumber(sessions.distinct),
    revenueText: fmtMoney(usd.cents),
    samplesHint: `${fmtNumber(fps.count, { compact: true })} samples${platform === "all" ? "" : ` · ${PLATFORM_LABEL[platform]}`}`,
  };
}

function expectedSessionRows(events, idMap, range, limit = 8) {
  const list = events.filter((e) => e.type === "session_complete" && within(e, range.from, range.to));
  list.sort((a, b) => {
    const ta = Date.parse(a.occurred_at);
    const tb = Date.parse(b.occurred_at);
    if (tb !== ta) return tb - ta;
    return String(idMap.get(b.id) ?? "").localeCompare(String(idMap.get(a.id) ?? ""));
  });
  return list.slice(0, limit);
}

function normalizeExpectedField(event, field) {
  const value = event.data[field];
  if (value === undefined) return undefined;
  if (field === "started_at" || field === "reported_at" || field === "resolved_at") return canonicalTime(value);
  return value;
}

function approx(actual, expected, label, tolerance = 1e-6) {
  check(actual !== null && actual !== undefined, `${label}: expected ${expected}, got ${actual}`);
  check(Math.abs(Number(actual) - Number(expected)) <= tolerance, `${label}: expected ${expected}, got ${actual}`);
}

async function expectStatus(res, status, label) {
  check(res.status === status, `${label}: expected HTTP ${status}, got ${res.status}: ${res.text.slice(0, 500)}`);
  return res;
}

async function waitUntil(predicate, label, timeout = 15_000) {
  const deadline = Date.now() + timeout;
  let lastError = null;
  while (Date.now() < deadline) {
    try {
      if (await predicate()) return;
    } catch (err) {
      lastError = err;
    }
    await sleep(70);
  }
  throw new Error(`Timed out waiting for ${label}${lastError ? `: ${lastError.message}` : ""}`);
}

function watchPage(page, originBaseUrl) {
  const consoleErrors = [];
  const externalRequests = [];
  const debug = Boolean(process.env.E2E_DEBUG);
  page.on("console", (msg) => {
    if (msg.type() === "error") {
      consoleErrors.push(msg.text());
      if (debug) console.error("[browser console]", msg.text());
    }
  });
  page.on("pageerror", (err) => {
    consoleErrors.push(`pageerror: ${err.message}`);
    if (debug) console.error("[browser pageerror]", err.message);
  });
  page.on("requestfailed", (req) => {
    const errorText = req.failure()?.errorText ?? "";
    // In-flight SDK queries are intentionally aborted by useDanaQuery when navigating between header pages.
    if (errorText === "net::ERR_ABORTED") return;
    const failure = `requestfailed: ${req.url()} ${errorText}`;
    consoleErrors.push(failure);
    if (debug) console.error("[browser requestfailed]", req.url(), errorText);
  });
  page.on("request", (req) => {
    try {
      if (new URL(req.url()).origin !== new URL(originBaseUrl).origin) externalRequests.push(req.url());
    } catch {
      externalRequests.push(req.url());
    }
  });
  return { consoleErrors, externalRequests };
}

async function waitForDashboardFrame(page) {
  const frame = page.frameLocator("iframe.dana-host-frame");
  await frame.locator(".dana-page-title").waitFor({ timeout: 30_000 });
  await frame.locator(".recharts-surface").nth(3).waitFor({ timeout: 15_000 });
  await sleep(250);
  return frame;
}

async function wideScreenshot(page, name) {
  if (!artifactsDir) return;
  const before = page.viewportSize();
  await page.setViewportSize({ width: 1440, height: 2400 });
  await sleep(450);
  await page.screenshot({ path: path.join(artifactsDir, name), fullPage: false });
  await page.setViewportSize(before);
  await sleep(250);
}

function expectErrorCode(res, code, label) {
  const actual = res.json?.error?.code;
  check(actual === code, `${label}: expected error code ${code}, got ${actual}: ${res.text.slice(0, 300)}`);
}

function valueOf(res, field) {
  return res.json?.data?.values?.[field];
}

async function main() {
  if (!fs.existsSync(binaryPath)) {
    throw new Error(`dana binary not found at ${binaryPath}. Run "make e2e" (or "make build").`);
  }
  if (artifactsDir) await fsp.mkdir(artifactsDir, { recursive: true });

  const schemaV1 = JSON.parse(await fsp.readFile(schemaSourcePath, "utf8"));
  const dashboardHtml = await fsp.readFile(dashboardSourcePath, "utf8");

  // ---------------------------------------------------------------------------
  // Start a real dana server
  // ---------------------------------------------------------------------------
  section("Starting dana server");
  const port = await freePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  tempDir = await fsp.mkdtemp(path.join(os.tmpdir(), "dana-e2e-"));
  const dbPath = path.join(tempDir, "dana.db");
  const masterKey = `e2e-master-${randomBytes(24).toString("base64url")}`;

  child = spawn(binaryPath, [], {
    env: {
      ...process.env,
      DANA_ADDR: `127.0.0.1:${port}`,
      DANA_DB_PATH: dbPath,
      DANA_MASTER_KEY: masterKey,
      DANA_PUBLIC_URL: baseUrl,
      DANA_LOG_LEVEL: "error",
      DANA_INGEST_RATE_PER_SEC: "0",
      DANA_INGEST_BURST: "0",
      DANA_MAX_INGEST_BATCH: "100",
      DANA_MAX_INGEST_BYTES: "262144",
      DANA_MAX_FUTURE_SKEW: "5m",
      DANA_MAX_EVENT_AGE: "0s",
      DANA_QUERY_MAX_RANGE_DAYS: "366",
      DANA_QUERY_MAX_ROWS: "1000",
      DANA_QUERY_MAX_RAW_ROWS: "200",
      DANA_QUERY_MAX_SCAN_ROWS: "250000",
      DANA_QUERY_TIMEOUT: "15s",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  child.stdout.on("data", (d) => (serverLog += d.toString()));
  child.stderr.on("data", (d) => (serverLog += d.toString()));

  const readyDeadline = Date.now() + 15_000;
  for (;;) {
    if (child.exitCode !== null) throw new Error(`dana exited before becoming ready (code ${child.exitCode}): ${serverLog}`);
    try {
      const response = await fetch(`${baseUrl}/readyz`);
      if (response.ok) break;
    } catch {
      // not listening yet
    }
    if (Date.now() > readyDeadline) throw new Error(`dana did not become ready in time: ${serverLog}`);
    await sleep(100);
  }
  check(true, "server is ready");

  const api = async (method, pathname, { token, body, headers = {} } = {}) => {
    const h = { ...headers };
    if (token) h.Authorization = `Bearer ${token}`;
    let payload;
    if (body !== undefined) {
      h["Content-Type"] = "application/json";
      payload = JSON.stringify(body);
    }
    const response = await fetch(baseUrl + pathname, { method, headers: h, body: payload });
    const text = await response.text();
    let json = null;
    if (text) {
      try {
        json = JSON.parse(text);
      } catch {
        json = null;
      }
    }
    return { status: response.status, headers: response.headers, json, text };
  };

  const now = new Date(Math.floor(Date.now() / 1000) * 1000);
  const rangeAll = { from: new Date(now.getTime() - 15 * DAY), to: new Date(now.getTime() + HOUR) };

  // ---------------------------------------------------------------------------
  // 1. Master key, application creation, auth boundaries
  // ---------------------------------------------------------------------------
  section("Master key + application");
  expectErrorCode(await expectStatus(await api("POST", "/v1/admin/apps", { body: { name: "Nope" } }), 401, "create without key"), "invalid_master_key", "create without key");
  const created = await expectStatus(await api("POST", "/v1/admin/apps", { token: masterKey, body: { name: "Atlas Arcade" } }), 201, "create app");
  const app = created.json.app;
  const appId = app.id;
  const publicKey = app.public_key;
  check(app.name === "Atlas Arcade" && app.schema_revision === 0 && app.dashboard === null, "new application starts clean");
  check(appId.startsWith("app_") && publicKey.startsWith("dpk_"), "application IDs and keys have prefixes");
  expectErrorCode(await expectStatus(await api("GET", "/v1/admin/apps", { token: publicKey }), 401, "public key on admin API"), "invalid_master_key", "public key on admin API");
  expectErrorCode(await expectStatus(await api("POST", "/v1/ingest", { token: masterKey, body: { events: [] } }), 401, "master key on ingest"), "invalid_public_key", "master key on ingest");
  const client = new AtlasArcadeClient({ baseUrl, publicKey });

  // ---------------------------------------------------------------------------
  // 2. Schema: preview, apply, ETag
  // ---------------------------------------------------------------------------
  section("Schema v1: every field type and constraint kind");
  const preview1 = await expectStatus(
    await api("POST", `/v1/admin/apps/${appId}/schema/preview`, { token: masterKey, body: { base_revision: 0, schema: schemaV1 } }),
    200,
    "preview v1",
  );
  check(preview1.json.breaking === false, "first schema is not breaking");
  check(preview1.json.next_revision === 1 && preview1.json.events_kept === 0 && preview1.json.events_purged === 0, "first preview counts are zero");
  for (const eventType of Object.keys(schemaV1.events)) {
    check(preview1.json.events[eventType]?.change === "added", `preview lists ${eventType} as added`);
    check(Array.isArray(preview1.json.events[eventType].changes), `${eventType} changes is an empty array, not null`);
  }
  expectErrorCode(await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 1, schema: schemaV1 } }), 409, "stale base revision"), "revision_conflict", "stale base revision");
  const apply1 = await expectStatus(
    await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 0, schema: schemaV1 } }),
    200,
    "apply v1",
  );
  check(apply1.json.revision === 1 && apply1.json.breaking === false, "schema v1 applied as revision 1");
  check(apply1.json.schema?.events?.fps_sample?.fields?.fps?.max === 600, "applied schema echoes stored constraints");

  const clientSchema1 = await client.schema();
  check(clientSchema1.status === 200 && clientSchema1.revision === "1" && clientSchema1.etag === '"schema-1"', "public schema exposes revision + ETag");
  check(Object.keys(clientSchema1.body.schema.events).length === 5, "schema exposes all five event types");
  const clientSchema304 = await client.schema(clientSchema1.etag);
  check(clientSchema304.status === 304 && clientSchema304.body === null, "If-None-Match returns 304");
  const preflight = await api("OPTIONS", "/v1/ingest");
  check(preflight.status === 204 && preflight.headers.get("access-control-allow-origin") === "*", "CORS preflight for ingestion works");

  // ---------------------------------------------------------------------------
  // 3. Example game client ingests all events + every invalid case
  // ---------------------------------------------------------------------------
  section("Atlas Arcade events: all types, all optional/required cases, all boundaries");
  const initialEvents = buildDemoEvents(now);
  const initialCounts = initialEvents.reduce((acc, e) => ({ ...acc, [e.type]: (acc[e.type] ?? 0) + 1 }), {});
  check(initialEvents.length === 199, `generator produced ${initialEvents.length} events (expected 199)`);
  check(
    Object.keys(initialCounts).length === 5,
    `dataset covers all five event types: ${JSON.stringify(initialCounts)}`,
  );
  const initialIngest = await client.ingest(initialEvents);
  check(initialIngest.rejected === 0, `all generated events valid, got rejections: ${JSON.stringify(initialIngest.results.filter((r) => r.status === "rejected").slice(0, 3))}`);
  check(initialIngest.accepted === initialEvents.length, `accepted count equals generated count (${initialEvents.length})`);
  check(initialIngest.schemaRevision === 1, "ingest response reports schema revision 1");
  const idMap = new Map(initialIngest.results.map((r) => [r.clientId, r.event_id]));
  check(idMap.has("edge.fps.min") && idMap.has("edge.fps.max") && idMap.has("edge.session.max") && idMap.has("edge.purchase.max"), "boundary edge events were accepted");

  // Idempotent retry of one already-ingested event.
  const firstEvent = initialEvents[0];
  const duplicate = await client.ingestOne(firstEvent);
  check(duplicate.duplicate === true && duplicate.event_id === idMap.get(firstEvent.id), "idempotent retry returns the original event id");
  check(initialEvents.filter((e) => e.data.gpu_tier !== undefined).length > 0, "some fps events carry optional gpu_tier (purge candidates later)");

  section("Rejected payloads exercise every schema constraint");
  const invalidCases = [
    {
      name: "missing required field",
      event: { id: "bad.required", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { platform: "windows" } },
      code: "schema_violation",
      field: "data.fps",
      issue: "required",
    },
    {
      name: "unknown data field",
      event: { id: "bad.extra", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: 60, platform: "windows", surprise: 1 } },
      code: "schema_violation",
      field: "data.surprise",
      issue: "unknown_field",
    },
    {
      name: "number wrong JSON type",
      event: { id: "bad.type", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: "high", platform: "windows" } },
      code: "schema_violation",
      field: "data.fps",
      issue: "invalid_type",
    },
    {
      name: "number below min",
      event: { id: "bad.min", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: -0.1, platform: "windows" } },
      code: "schema_violation",
      field: "data.fps",
      issue: "min",
    },
    {
      name: "number above max",
      event: { id: "bad.max", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: 600.1, platform: "windows" } },
      code: "schema_violation",
      field: "data.fps",
      issue: "max",
    },
    {
      name: "string enum",
      event: { id: "bad.enum", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: 60, platform: "solaris" } },
      code: "schema_violation",
      field: "data.platform",
      issue: "enum",
    },
    {
      name: "string max_length",
      event: { id: "bad.maxlen", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: { fps: 60, platform: "windows", level: "x".repeat(65) } },
      code: "schema_violation",
      field: "data.level",
      issue: "max_length",
    },
    {
      name: "string min_length",
      event: { id: "bad.minlen", type: "session_complete", device_id: "device-bad", occurred_at: now.toISOString(), data: { session_id: "ab", duration_ms: 0, completed: true, started_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.session_id",
      issue: "min_length",
    },
    {
      name: "integer fractional",
      event: { id: "bad.frac", type: "session_complete", device_id: "device-bad", occurred_at: now.toISOString(), data: { session_id: "abc", duration_ms: 1.5, completed: true, started_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.duration_ms",
      issue: "not_integer",
    },
    {
      name: "integer above max",
      event: { id: "bad.intmax", type: "purchase", device_id: "device-bad", occurred_at: now.toISOString(), data: { product_id: "sku", price_cents: 1000001, currency: "USD" } },
      code: "schema_violation",
      field: "data.price_cents",
      issue: "max",
    },
    {
      name: "integer below min",
      event: { id: "bad.intmin", type: "session_complete", device_id: "device-bad", occurred_at: now.toISOString(), data: { session_id: "abc", duration_ms: -1, completed: true, started_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.duration_ms",
      issue: "min",
    },
    {
      name: "boolean wrong type",
      event: { id: "bad.bool", type: "session_complete", device_id: "device-bad", occurred_at: now.toISOString(), data: { session_id: "abc", duration_ms: 10, completed: "yes", started_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.completed",
      issue: "invalid_type",
    },
    {
      name: "timestamp invalid string",
      event: { id: "bad.ts", type: "session_complete", device_id: "device-bad", occurred_at: now.toISOString(), data: { session_id: "abc", duration_ms: 10, completed: true, started_at: "yesterday" } },
      code: "schema_violation",
      field: "data.started_at",
      issue: "invalid_timestamp",
    },
    {
      name: "optional field null",
      event: { id: "bad.null", type: "purchase", device_id: "device-bad", occurred_at: now.toISOString(), data: { product_id: "sku", price_cents: 10, currency: "USD", discount_pct: null } },
      code: "schema_violation",
      field: "data.discount_pct",
      issue: "null",
    },
    {
      name: "error message below min_length",
      event: { id: "bad.msg.min", type: "error_report", device_id: "device-bad", occurred_at: now.toISOString(), data: { error_code: "E_GPU", message: "", fatal: false, reported_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.message",
      issue: "min_length",
    },
    {
      name: "error message above max_length",
      event: { id: "bad.msg.max", type: "error_report", device_id: "device-bad", occurred_at: now.toISOString(), data: { error_code: "E_GPU", message: "m".repeat(201), fatal: false, reported_at: now.toISOString() } },
      code: "schema_violation",
      field: "data.message",
      issue: "max_length",
    },
    {
      name: "currency enum",
      event: { id: "bad.currency", type: "purchase", device_id: "device-bad", occurred_at: now.toISOString(), data: { product_id: "sku", price_cents: 10, currency: "GBP" } },
      code: "schema_violation",
      field: "data.currency",
      issue: "enum",
    },
    {
      name: "payload-free event rejects unknown field",
      event: { id: "bad.ping", type: "health_ping", device_id: "device-bad", occurred_at: now.toISOString(), data: { unexpected: true } },
      code: "schema_violation",
      field: "data.unexpected",
      issue: "unknown_field",
    },
    {
      name: "empty device_id",
      event: { id: "bad.device", type: "health_ping", device_id: "   ", occurred_at: now.toISOString(), data: {} },
      code: "invalid_device_id",
    },
    {
      name: "bad idempotency key",
      event: { id: "bad id!", type: "health_ping", device_id: "device-bad", occurred_at: now.toISOString(), data: {} },
      code: "invalid_event_id",
    },
    {
      name: "bad occurred_at",
      event: { id: "bad.occ", type: "health_ping", device_id: "device-bad", occurred_at: "not-a-date", data: {} },
      code: "invalid_occurred_at",
    },
    {
      name: "occurred_at in the future",
      event: { id: "bad.future", type: "health_ping", device_id: "device-bad", occurred_at: new Date(now.getTime() + 10 * 60_000).toISOString(), data: {} },
      code: "occurred_at_in_future",
    },
    {
      name: "missing data object",
      event: { id: "bad.nodata", type: "health_ping", device_id: "device-bad", occurred_at: now.toISOString() },
      code: "invalid_event",
    },
    {
      name: "null data object",
      event: { id: "bad.nulldata", type: "fps_sample", device_id: "device-bad", occurred_at: now.toISOString(), data: null },
      code: "invalid_event",
    },
    {
      name: "unknown event type",
      event: { id: "bad.type.unknown", type: "never_seen", device_id: "device-bad", occurred_at: now.toISOString(), data: {} },
      code: "unknown_event_type",
    },
  ];
  for (const tc of invalidCases) {
    const result = await client.ingestOne(tc.event);
    check(result.status === "rejected" && result.code === tc.code, `${tc.name}: expected ${tc.code}, got ${result.status}/${result.code}`);
    if (tc.code === "schema_violation") {
      check(result.details?.current_revision === 1, `${tc.name}: reports current revision`);
      const issue = (result.details?.issues ?? []).find((item) => item.field === tc.field && item.code === tc.issue);
      check(Boolean(issue), `${tc.name}: expected issue ${tc.field}/${tc.issue}, got ${JSON.stringify(result.details?.issues)}`);
    }
  }
  check(true, `${invalidCases.length} invalid payloads rejected with correct codes/issues`);

  // ---------------------------------------------------------------------------
  // 4. Publish the example dashboard
  // ---------------------------------------------------------------------------
  section("Publish Atlas Arcade dashboard");
  expectErrorCode(await expectStatus(await api("POST", `/v1/admin/apps/${appId}/dashboard/rotate-token`, { token: masterKey }), 404, "rotate before publish"), "dashboard_not_found", "rotate before publish");
  const publish = await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/dashboard`, { token: masterKey, body: { html: dashboardHtml } }), 201, "publish dashboard");
  const dash = publish.json.dashboard;
  const dashboardId = dash.id;
  const dashboardPath = dash.path;
  let readToken = dash.token;
  let dashboardUrl = dash.url;
  check(dashboardId.startsWith("dsh_") && readToken.startsWith("drd_") && dash.version === 1, "dashboard id/token/version");
  check(dashboardPath === `/d/${dashboardId}`, "dashboard path");
  check(dashboardUrl === `${baseUrl}${dashboardPath}#k=${readToken}`, "sharing URL carries absolute base and fragment token");
  const appAfterPublish = await api("GET", `/v1/admin/apps/${appId}`, { token: masterKey });
  check(appAfterPublish.text.includes(readToken) === false, "GET app never exposes the read token");
  check(appAfterPublish.json.app.dashboard.id === dashboardId && appAfterPublish.json.app.dashboard.path === dashboardPath, "app metadata records dashboard id/path");

  // /d/{id} is dana's host shell (header + default dashboard iframe); /frame serves the uploaded HTML.
  const hostFetch = await fetch(baseUrl + dashboardPath);
  const hostHtml = await hostFetch.text();
  const hostCsp = hostFetch.headers.get("content-security-policy") ?? "";
  check(hostFetch.status === 200 && hostHtml.includes('id="host-root"') && hostHtml.includes("/assets/"), "host page serves the dana shell");
  check(hostCsp.includes("default-src 'none'") && hostCsp.includes("connect-src 'self'") && hostCsp.includes("frame-src 'self'") && hostCsp.includes("frame-ancestors 'none'") && hostCsp.includes("script-src 'self'") && !hostCsp.includes("unsafe-eval"), "host CSP is strict and frames only same-origin dashboards");
  check(hostFetch.headers.get("cache-control") === "no-store" && hostFetch.headers.get("x-frame-options") === "DENY" && hostFetch.headers.get("referrer-policy") === "no-referrer", "host security headers present");
  const frameFetch = await fetch(baseUrl + dashboardPath + "/frame");
  const frameCsp = frameFetch.headers.get("content-security-policy") ?? "";
  check(frameFetch.status === 200 && (await frameFetch.text()) === dashboardHtml, "iframe route returns uploaded dashboard HTML");
  check(frameCsp.includes("default-src 'none'") && frameCsp.includes("connect-src 'self'") && frameCsp.includes("frame-ancestors 'self'") && frameCsp.includes("script-src 'self' 'unsafe-inline'") && !frameCsp.includes("unsafe-eval"), "dashboard frame CSP is strict and only frameable by the same-origin host");
  check(frameFetch.headers.get("x-frame-options") === "SAMEORIGIN" && frameFetch.headers.get("cache-control") === "no-store", "dashboard frame headers present");
  for (const dataPath of [dashboardPath + "/data", dashboardPath + "/data/fps_sample"]) {
    const dataShell = await fetch(baseUrl + dataPath);
    const dataHtml = await dataShell.text();
    check(dataShell.status === 200 && dataHtml.includes('id="host-root"'), `data browser route ${dataPath} serves the host shell`);
  }

  // ---------------------------------------------------------------------------
  // 5. Query API checks against JS-computed expectations
  // ---------------------------------------------------------------------------
  section("Query API: all operations, metrics, filters, buckets, distribution, rows");
  expectErrorCode(await expectStatus(await api("POST", "/v1/query", { body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 401, "query without token"), "invalid_read_token", "query without token");
  for (const wrong of [masterKey, publicKey]) {
    expectErrorCode(await expectStatus(await api("POST", "/v1/query", { token: wrong, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 401, "query with non-read credential"), "invalid_read_token", "query with non-read credential");
  }
  const query = async (body) => api("POST", "/v1/query", { token: readToken, body });
  const schemaViaDashboard = await expectStatus(await api("GET", "/v1/dashboard/schema", { token: readToken }), 200, "dashboard schema");
  check(schemaViaDashboard.json.revision === 1 && Object.keys(schemaViaDashboard.json.schema.events).length === 5, "dashboard schema endpoint mirrors revision 1");
  check(schemaViaDashboard.json.app?.id === appId && schemaViaDashboard.json.app?.name === "Atlas Arcade", "dashboard schema endpoint includes app identity for the host header");

  const fpsAll = expectedFpsStats(initialEvents, rangeAll);
  const summary = await expectStatus(
    await query({
      op: "summary",
      event: "fps_sample",
      range: wireRange(rangeAll),
      metrics: [
        { op: "count" },
        { op: "avg", field: "fps", as: "avg_fps" },
        { op: "sum", field: "fps", as: "sum_fps" },
        { op: "min", field: "fps" },
        { op: "max", field: "fps" },
        { op: "p50", field: "fps" },
        { op: "p95", field: "fps" },
        { op: "count_distinct", field: "platform", as: "platforms" },
      ],
    }),
    200,
    "summary",
  );
  check(summary.json.schema_revision === 1 && summary.json.op === "summary", "summary envelope");
  approx(valueOf(summary, "count"), fpsAll.count, "summary count");
  approx(valueOf(summary, "avg_fps"), fpsAll.avg, "summary avg_fps");
  approx(valueOf(summary, "sum_fps"), fpsAll.sum, "summary sum_fps");
  approx(valueOf(summary, "min_fps"), fpsAll.min, "summary min_fps");
  approx(valueOf(summary, "max_fps"), fpsAll.max, "summary max_fps");
  approx(valueOf(summary, "p50_fps"), fpsAll.p50, "summary p50_fps");
  approx(valueOf(summary, "p95_fps"), fpsAll.p95, "summary p95_fps");
  approx(valueOf(summary, "platforms"), fpsAll.platforms, "summary count_distinct");

  const healthSummary = await expectStatus(await query({ op: "summary", event: "health_ping", range: wireRange(rangeAll), metrics: [{ op: "count" }] }), 200, "ping count");
  approx(valueOf(healthSummary, "count"), 10, "only the 10 valid health_ping events exist");
  check(initialCounts.health_ping === 10, "generator produced 10 health pings");

  const rangeStr = wireRange(rangeAll);
  const countWith = async (event, filter) => {
    const res = await expectStatus(await query({ op: "summary", event, range: rangeStr, filters: [filter], metrics: [{ op: "count" }] }), 200, `filter ${filter.field}/${filter.op}`);
    return valueOf(res, "count");
  };
  const inAll = (type, predicate = () => true) => initialEvents.filter((e) => e.type === type && within(e, rangeAll.from, rangeAll.to) && predicate(e)).length;
  const filterExpectations = [
    ["fps windows eq", "fps_sample", { field: "platform", op: "eq", value: "windows" }, inAll("fps_sample", (e) => e.data.platform === "windows")],
    ["fps contains win", "fps_sample", { field: "platform", op: "contains", value: "win" }, inAll("fps_sample", (e) => e.data.platform.includes("win"))],
    ["fps in web/ios", "fps_sample", { field: "platform", op: "in", value: ["web", "ios"] }, inAll("fps_sample", (e) => ["web", "ios"].includes(e.data.platform))],
    ["fps not_in windows/linux", "fps_sample", { field: "platform", op: "not_in", value: ["windows", "linux"] }, inAll("fps_sample", (e) => !["windows", "linux"].includes(e.data.platform))],
    ["fps ne windows (null-safe all present)", "fps_sample", { field: "platform", op: "ne", value: "windows" }, inAll("fps_sample", (e) => e.data.platform !== "windows")],
    ["fps gte 100", "fps_sample", { field: "fps", op: "gte", value: 100 }, inAll("fps_sample", (e) => e.data.fps >= 100)],
    ["fps lt 20", "fps_sample", { field: "fps", op: "lt", value: 20 }, inAll("fps_sample", (e) => e.data.fps < 20)],
    ["fps level contains level-", "fps_sample", { field: "level", op: "contains", value: "level-" }, inAll("fps_sample", (e) => typeof e.data.level === "string" && e.data.level.includes("level-"))],
    ["fps optional level ne excludes missing", "fps_sample", { field: "level", op: "ne", value: "level-1" }, inAll("fps_sample", (e) => e.data.level !== undefined && e.data.level !== "level-1")],
    ["fps enum-outside filter is valid empty", "fps_sample", { field: "platform", op: "eq", value: "solaris" }, 0],
    ["session completed eq true", "session_complete", { field: "completed", op: "eq", value: true }, inAll("session_complete", (e) => e.data.completed === true)],
    ["error fatal eq true", "error_report", { field: "fatal", op: "eq", value: true }, inAll("error_report", (e) => e.data.fatal === true)],
    ["error message contains save", "error_report", { field: "message", op: "contains", value: "save" }, inAll("error_report", (e) => e.data.message.includes("save"))],
    ["purchase currency in EUR/JPY", "purchase", { field: "currency", op: "in", value: ["EUR", "JPY"] }, inAll("purchase", (e) => ["EUR", "JPY"].includes(e.data.currency))],
    ["session region in eu/us", "session_complete", { field: "region", op: "in", value: ["eu", "us"] }, inAll("session_complete", (e) => ["eu", "us"].includes(e.data.region))],
  ];
  for (const [label, event, filter, expected] of filterExpectations) {
    const actual = await countWith(event, filter);
    approx(actual, expected, `filter ${label}`);
  }
  const threshold = new Date(now.getTime() - 7 * DAY);
  const timestampFilter = { field: "started_at", op: "gte", value: offsetIso(threshold, 2) };
  const expectedStarted = inAll("session_complete", (e) => Date.parse(e.data.started_at) >= threshold.getTime());
  approx(await countWith("session_complete", timestampFilter), expectedStarted, "filter timestamp offset normalized to UTC");
  check(expectedStarted > 0, "timestamp filter matched some sessions");

  // Timeseries: daily buckets, SQL aggregates + percentiles.
  const dayBuckets = new Map();
  for (const e of initialEvents) {
    if (e.type !== "fps_sample" || !within(e, rangeAll.from, rangeAll.to)) continue;
    const key = new Date(Date.parse(e.occurred_at)).toISOString().slice(0, 10);
    if (!dayBuckets.has(key)) dayBuckets.set(key, []);
    dayBuckets.get(key).push(e.data.fps);
  }
  const dayKeys = [...dayBuckets.keys()].sort();
  const tsRes = await expectStatus(
    await query({
      op: "timeseries",
      event: "fps_sample",
      range: rangeStr,
      interval: "day",
      metrics: [
        { op: "count" },
        { op: "avg", field: "fps", as: "avg_fps" },
        { op: "p95", field: "fps", as: "p95_fps" },
      ],
    }),
    200,
    "timeseries day",
  );
  const tsRows = tsRes.json.data.rows;
  check(tsRows.length === dayKeys.length, `timeseries day buckets ${tsRows.length} vs expected ${dayKeys.length}`);
  dayKeys.forEach((key, index) => {
    const vals = sortedNumbers(dayBuckets.get(key));
    const row = tsRows[index];
    check(row.bucket === `${key}T00:00:00Z` && Object.keys(row.group).length === 0, `timeseries bucket ${key}`);
    approx(row.values.count, vals.length, `timeseries count ${key}`);
    approx(row.values.avg_fps, clean6(vals.reduce((a, b) => a + b, 0) / vals.length), `timeseries avg ${key}`);
    approx(row.values.p95_fps, percentile(vals, 0.95), `timeseries p95 ${key}`);
  });
  check(tsRes.json.meta.interval === "day" && tsRes.json.meta.scanned === fpsAll.count, "timeseries meta scanned/interval");

  // Grouped percentile-only timeseries (covers percentile path without SQL aggregates).
  const pctOnly = await expectStatus(
    await query({
      op: "breakdown",
      event: "fps_sample",
      range: rangeStr,
      group_by: ["platform"],
      metrics: [{ op: "p50", field: "fps", as: "p50_fps" }],
    }),
    200,
    "breakdown p50 only",
  );
  for (const row of pctOnly.json.data.rows) {
    const platform = row.group.platform;
    const vals = sortedNumbers(fpsValues(initialEvents, rangeAll, platform));
    approx(row.values.p50_fps, percentile(vals, 0.5), `breakdown p50 ${platform}`);
  }

  // Breakdown: mixed metrics, boolean filters, integer and missing optional group values, truncation.
  const sessionsBreakdown = await expectStatus(
    await query({
      op: "breakdown",
      event: "session_complete",
      range: rangeStr,
      group_by: ["region"],
      filters: [{ field: "completed", op: "eq", value: true }],
      metrics: [{ op: "count", as: "completed" }],
    }),
    200,
    "sessions breakdown",
  );
  const sessionGroups = new Map();
  for (const e of initialEvents.filter((ev) => ev.type === "session_complete" && ev.data.completed === true && within(ev, rangeAll.from, rangeAll.to))) {
    const key = e.data.region ?? null;
    sessionGroups.set(key, (sessionGroups.get(key) ?? 0) + 1);
  }
  check(sessionsBreakdown.json.data.rows.length === sessionGroups.size, "sessions breakdown includes missing-region group");
  for (const row of sessionsBreakdown.json.data.rows) {
    check(Object.prototype.hasOwnProperty.call(row.group, "region"), "group includes region key even when null");
    approx(row.values.completed, sessionGroups.get(row.group.region ?? null), `sessions per region ${row.group.region}`);
  }
  const errorBreakdown = await query({ op: "breakdown", event: "error_report", range: rangeStr, group_by: ["error_code"], metrics: [{ op: "count", as: "errors" }] });
  const errorGroups = new Map();
  for (const e of initialEvents.filter((ev) => ev.type === "error_report" && within(ev, rangeAll.from, rangeAll.to))) {
    errorGroups.set(e.data.error_code, (errorGroups.get(e.data.error_code) ?? 0) + 1);
  }
  check(errorBreakdown.json.data.rows.length === errorGroups.size, "all error codes present");
  for (const row of errorBreakdown.json.data.rows) {
    approx(row.values.errors, errorGroups.get(row.group.error_code), `errors per code ${row.group.error_code}`);
  }
  const truncatedBreakdown = await query({ op: "breakdown", event: "error_report", range: rangeStr, group_by: ["error_code"], metrics: [{ op: "count" }], limit: 2 });
  check(truncatedBreakdown.json.data.rows.length === 2 && truncatedBreakdown.json.data.truncated === true && truncatedBreakdown.json.meta.limit === 2, "breakdown limit + truncated flag");

  // Distribution: 12 bins, histogram bucket counts sum to n, exact stats.
  const distRes = await expectStatus(await query({ op: "distribution", event: "fps_sample", range: rangeStr, field: "fps", bins: 12 }), 200, "distribution");
  const sortedFps = sortedNumbers(fpsValues(initialEvents, rangeAll));
  const distStats = distRes.json.data.stats;
  approx(distStats.count, sortedFps.length, "distribution count");
  approx(distStats.min, sortedFps[0], "distribution min");
  approx(distStats.max, sortedFps.at(-1), "distribution max");
  approx(distStats.avg, clean6(sortedFps.reduce((a, b) => a + b, 0) / sortedFps.length), "distribution avg");
  approx(distStats.p50, percentile(sortedFps, 0.5), "distribution p50");
  approx(distStats.p90, percentile(sortedFps, 0.9), "distribution p90");
  approx(distStats.p95, percentile(sortedFps, 0.95), "distribution p95");
  approx(distStats.p99, percentile(sortedFps, 0.99), "distribution p99");
  check(distRes.json.data.buckets.length === 12, "distribution returns 12 buckets");
  approx(distRes.json.data.buckets.reduce((sum, b) => sum + b.count, 0), sortedFps.length, "distribution bucket counts sum");
  approx(distRes.json.data.buckets[0].lower, sortedFps[0], "first bucket lower bound");
  approx(distRes.json.data.buckets.at(-1).upper, sortedFps.at(-1), "last bucket upper bound");

  // Rows: newest-first order (occurred_at DESC, event_id DESC), selected fields, optional omission, limit/truncated.
  const rowsRes = await expectStatus(
    await query({
      op: "rows",
      event: "session_complete",
      range: rangeStr,
      fields: ["session_id", "duration_ms", "completed", "region", "is_premium", "started_at"],
      limit: 5,
    }),
    200,
    "rows",
  );
  const expectedRows = expectedSessionRows(initialEvents, idMap, rangeAll, 5);
  check(rowsRes.json.data.rows.length === 5 && rowsRes.json.data.truncated === true && rowsRes.json.meta.limit === 5, "rows limit + truncated flag");
  expectedRows.forEach((ev, index) => {
    const got = rowsRes.json.data.rows[index];
    check(got.event_id === idMap.get(ev.id), `row ${index} event order/id`);
    check(got.device_id === ev.device_id, `row ${index} device_id`);
    check(got.occurred_at === canonicalTime(ev.occurred_at), `row ${index} canonical occurred_at`);
    const fields = ["session_id", "duration_ms", "completed", "region", "is_premium", "started_at"];
    check(Object.keys(got.data).sort().join(",") === fields.filter((f) => ev.data[f] !== undefined).sort().join(","), `row ${index} optional field omission`);
    for (const field of fields) {
      const expected = normalizeExpectedField(ev, field);
      if (expected === undefined) check(got.data[field] === undefined, `row ${index} omitted ${field}`);
      else check(got.data[field] === expected, `row ${index} ${field} = ${got.data[field]}, expected ${expected}`);
    }
  });

  // ---------------------------------------------------------------------------
  // 6. Browser E2E: host header + default dashboard + built-in data browsers
  // ---------------------------------------------------------------------------
  section("Browser: host header + default dashboard in iframe, all charts, CSP, same-origin");
  browser = await launchBrowser();
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1, colorScheme: "light" });
  const page = await context.newPage();
  const { consoleErrors, externalRequests } = watchPage(page, baseUrl);

  const navResponse = await page.goto(dashboardUrl, { waitUntil: "networkidle", timeout: 30_000 });
  check(navResponse.status() === 200, "browser navigated to the host dashboard page");
  const browserCsp = navResponse.headers()["content-security-policy"] ?? "";
  check(browserCsp.includes("default-src 'none'") && browserCsp.includes("frame-src 'self'") && browserCsp.includes("script-src 'self'") && !browserCsp.includes("unsafe-eval"), "host CSP active in browser");

  // The always-present system header: app branding + Dashboard + one item per event type + theme toggle.
  await page.locator(".dana-host-header").waitFor({ timeout: 15_000 });
  await waitUntil(async () => (await page.locator(".dana-host-app-name").textContent()) === "Atlas Arcade", "header app name");
  check((await page.locator(".dana-host-app-name").textContent()) === "Atlas Arcade", "header always shows the application branding");
  check((await page.locator(".dana-host-brand-mark").innerText()) === "A", "app brand mark uses the application initial");
  check((await page.locator(".dana-host-brand").getAttribute("href")).startsWith(dashboardPath + "#k="), "app brand links to the dashboard with the token fragment");
  check((await page.locator(".dana-host-nav-link").first().textContent()) === "Dashboard", "header has a Dashboard item");
  check(await page.locator(".dana-host-nav-link").first().evaluate((el) => el.classList.contains("is-active")), "Dashboard is the default active page");
  check((await page.locator(".dana-host-event-link").count()) === 5, "each event type is its own header item");
  check((await page.locator(".dana-host-event-link").allInnerTexts()).join("|") === "Error Report|FPS Sample|Health Ping|Purchase|Session Complete", "header event items use readable schema display names");
  check((await page.locator(".dana-host-theme").count()) === 1, "the system header owns the light/dark toggle");
  check((await page.locator(".dana-host-rev").textContent()).trim() === "schema v1", "header shows active schema revision");
  check(new URL(page.url()).pathname === dashboardPath, "default URL is the main dashboard path");
  check((await page.locator("iframe.dana-host-frame").count()) === 1, "the uploaded main dashboard is rendered in the host frame by default");

  let frame = await waitForDashboardFrame(page);
  const expected7d = expectedDashboardStats(initialEvents, now, "7d", "all");
  const frameTheme = () => frame.locator("html").evaluate((el) => el.dataset.theme ?? "");
  await waitUntil(async () => (await page.title()) === "Atlas Arcade · dana dashboard", "host document title");
  check((await frame.locator(".dana-page-title").innerText()) === "Atlas Arcade", "uploaded dashboard hero title is the default content");
  check((await frame.locator(".dana-eyebrow").textContent()) === "Complete example app", "uploaded dashboard eyebrow");
  check((await frame.locator(".recharts-surface").count()) >= 4, "four Recharts charts rendered inside the frame");
  check((await frame.locator(".dana-error").count()) === 0, "no error states on initial dashboard load");
  check((await frame.locator(".dana-stat-value").allInnerTexts()).join("|") === [expected7d.avgText, expected7d.p95Text, expected7d.sessionsText, expected7d.revenueText].join("|"), "four stat cards match computed expectation");
  check((await frame.locator(".dana-stat-hint").nth(0).innerText()) === expected7d.samplesHint, "avg FPS hint shows sample count");
  const cardTitles = await frame.locator(".dana-card-title").allInnerTexts();
  for (const title of ["Frame rate over time", "Frame-time distribution", "Sessions by region", "Errors by type", "Recent sessions", "State playground"]) {
    check(cardTitles.includes(title), `card title "${title}" present`);
  }
  const fatalBadgeText = expected7d.fatal > 0 ? `${fmtNumber(expected7d.fatal)} fatal` : null;
  const errorsCard = frame.locator(".dana-chart-card").filter({ hasText: "Errors by type" });
  if (fatalBadgeText) check((await errorsCard.locator(".dana-badge").first().innerText()).includes(fatalBadgeText), "fatal errors badge matches summary filter");
  await wideScreenshot(page, "example-light.png");

  section("Browser: system-header light/dark mode, no dashboard header, persisted theme + frame sync");
  const areaCurve = frame.locator(".recharts-area-curve").first();
  const lightStroke = await areaCurve.getAttribute("stroke");
  check((await frame.locator(".dana-topbar").count()) === 0, "the example dashboard has no own header/topbar");
  check((await frame.locator(".dana-icon-button").count()) === 0, "the example dashboard does not duplicate the theme toggle");
  check((await frameTheme()) === "light", "dashboard starts in light theme");
  check((await page.evaluate(() => document.documentElement.dataset.theme)) === "light", "system header starts in light theme");
  check(lightStroke === "#0071e3", `light chart accent (got ${lightStroke})`);
  const lightBg = await frame.locator("body").evaluate((el) => getComputedStyle(el).backgroundColor);
  await page.locator(".dana-host-theme").click();
  await sleep(400);
  check((await page.evaluate(() => document.documentElement.dataset.theme)) === "dark", "header ThemeToggle switches the host to dark");
  await waitUntil(async () => (await frameTheme()) === "dark", "dashboard frame follows the header theme");
  check((await page.evaluate(() => localStorage.getItem("dana-theme"))) === "dark", "theme choice is persisted");
  check((await frame.locator(".recharts-area-curve").first().getAttribute("stroke")) === "#2997ff", "charts switch to dark palette via useTheme");
  const darkBg = await frame.locator("body").evaluate((el) => getComputedStyle(el).backgroundColor);
  check(lightBg !== darkBg, "dashboard background changes with the theme");
  await wideScreenshot(page, "example-dark.png");
  await page.reload({ waitUntil: "networkidle" });
  frame = await waitForDashboardFrame(page);
  check((await page.evaluate(() => document.documentElement.dataset.theme)) === "dark", "system header restores dark theme after reload");
  await waitUntil(async () => (await frame.locator("html").evaluate((el) => el.dataset.theme)) === "dark", "dashboard frame restores dark theme after reload");
  await page.locator(".dana-host-theme").click();
  await sleep(350);
  check((await page.evaluate(() => document.documentElement.dataset.theme)) === "light", "header ThemeToggle returns the host to light");
  await waitUntil(async () => (await frame.locator("html").evaluate((el) => el.dataset.theme)) === "light", "dashboard frame returns to light");

  section("Browser: range SegmentedControl, platform Select, live stat updates");
  const waitForStats = async (rangeKey, platform) => {
    const expected = expectedDashboardStats(initialEvents, now, rangeKey, platform);
    await waitUntil(async () => {
      const values = await frame.locator(".dana-stat-value").allInnerTexts();
      const hint = await frame.locator(".dana-stat-hint").first().textContent();
      return (
        values.length === 4 &&
        values[0] === expected.avgText &&
        values[1] === expected.p95Text &&
        values[2] === expected.sessionsText &&
        values[3] === expected.revenueText &&
        hint === expected.samplesHint
      );
    }, `dashboard stats for ${rangeKey}/${platform}`);
    return expected;
  };
  await frame.locator(".example-toolbar").getByRole("button", { name: "24 hours", exact: true }).click();
  const expected24h = await waitForStats("24h", "all");
  await waitUntil(async () => (await errorsCard.locator(".dana-badge").first().innerText()).includes(`${fmtNumber(expected24h.fatal)} fatal`), "fatal badge for 24 hours");

  await frame.locator(".example-toolbar").getByRole("button", { name: "30 days", exact: true }).click();
  const expected30d = await waitForStats("30d", "all");
  check(expected30d.fps.count > expected7d.fps.count, "30 days includes more samples than 7 days");

  await frame.locator(".example-toolbar select").selectOption("windows");
  const expected30dWin = await waitForStats("30d", "windows");
  check(expected30dWin.fps.count < expected30d.fps.count, "platform filter narrows FPS samples");
  check((await frame.locator(".dana-stat-hint").nth(0).innerText()).endsWith("· Windows"), "platform filter is named in the hint");

  await frame.locator(".example-toolbar").getByRole("button", { name: "7 days", exact: true }).click();
  await waitForStats("7d", "windows");
  check((await frame.locator(".dana-chart-card").filter({ hasText: "Frame rate over time" }).locator(".recharts-surface").count()) === 1, "FPS chart still renders after filters change");

  section("Browser: DataTable rows + loading/empty/error states + retry");
  const tableCard = frame.locator(".dana-table-card").filter({ hasText: "Recent sessions" });
  const expectedTable = expectedSessionRows(initialEvents, idMap, rangeFor(now, "7d"), 8);
  check((await tableCard.locator("tbody tr").count()) === 8, "table shows 8 session rows");
  check((await tableCard.locator("tbody tr").first().locator("td").first().innerText()).trim() === expectedTable[0].data.session_id, "table first row is the newest session");
  await tableCard.getByRole("button", { name: "Loading", exact: true }).click();
  check((await tableCard.locator(".dana-skeleton").count()) >= 4, "table loading state uses Skeleton placeholders");
  await tableCard.getByRole("button", { name: "Empty", exact: true }).click();
  check((await tableCard.locator(".dana-empty").count()) === 1 && (await tableCard.locator(".dana-empty").innerText()).includes("No sessions in this view"), "table empty state");
  await tableCard.getByRole("button", { name: "Error", exact: true }).click();
  check((await tableCard.locator(".dana-error").count()) === 1 && (await tableCard.locator(".dana-error").innerText()).includes("Simulated DataTable error"), "table error state");
  await tableCard.locator(".dana-error").getByRole("button", { name: "Try again" }).click();
  check((await tableCard.locator("tbody tr").count()) === 8 && (await tableCard.locator(".dana-error").count()) === 0, "table retry restores rows");

  section("Browser: ChartCard state playground + full @dana/ui control kit");
  const playgroundCard = frame.locator(".dana-chart-card").filter({ hasText: "State playground" });
  await playgroundCard.getByRole("button", { name: "Loading", exact: true }).click();
  check((await playgroundCard.locator(".dana-chart-skeleton").count()) === 1 && (await playgroundCard.locator(".dana-skeleton").count()) >= 2, "ChartCard loading state renders a skeleton chart");
  await playgroundCard.getByRole("button", { name: "Empty", exact: true }).click();
  check((await playgroundCard.locator(".dana-empty").count()) === 1 && (await playgroundCard.locator(".dana-empty").innerText()).includes("Simulated empty result"), "ChartCard empty state");
  await playgroundCard.getByRole("button", { name: "Error", exact: true }).click();
  check((await playgroundCard.locator(".dana-error").count()) === 1 && (await playgroundCard.locator(".dana-error").innerText()).includes("Simulated error"), "ChartCard error state");
  await screenshot(page, "example-states.png");
  await playgroundCard.locator(".dana-error").getByRole("button", { name: "Try again" }).click();
  check((await playgroundCard.locator(".demo-inset").count()) === 1, "Try again returns ChartCard to Ready");
  check((await playgroundCard.locator(".dana-segment.is-active").innerText()) === "Ready", "SegmentedControl now shows Ready active");
  check((await playgroundCard.locator(".demo-inset.dana-glass").count()) === 1, "GlassCard rendered inside the playground");
  for (const variant of ["primary", "secondary", "ghost", "danger"]) {
    check((await playgroundCard.locator(`.demo-inset .dana-button-${variant}`).count()) === 1, `Button ${variant} variant present`);
  }
  check((await playgroundCard.locator(".demo-inset .dana-badge").count()) === 7, "all seven Badge tones rendered");
  check((await playgroundCard.locator(".demo-inset .dana-spinner").count()) === 1, "Spinner rendered in the kit");
  await playgroundCard.locator(".demo-inset").getByRole("button", { name: "Simulate error", exact: true }).click();
  check((await playgroundCard.locator(".dana-error").count()) === 1, "danger button switches to error state");
  await playgroundCard.locator(".dana-error").getByRole("button", { name: "Try again" }).click();
  check((await playgroundCard.locator(".demo-inset").count()) === 1, "danger-button error cleared via retry");

  // Ghost button clears the platform filter; primary button refreshes with a spinner.
  await playgroundCard.locator(".demo-inset").getByRole("button", { name: "All platforms", exact: true }).click();
  const expected7dAfterGhost = await waitForStats("7d", "all");
  check((await frame.locator(".example-toolbar select").inputValue()) === "all", "ghost button clears the platform filter");
  await playgroundCard.locator(".demo-inset").getByRole("button", { name: "Refresh everything", exact: true }).click();
  await waitUntil(async () => frame.locator(".demo-inset .dana-button-primary").evaluate((el) => el.classList.contains("is-loading")), "primary refresh spinner", 1500);
  await waitUntil(async () => !(await frame.locator(".demo-inset .dana-button-primary").evaluate((el) => el.classList.contains("is-loading"))), "primary refresh completion", 4000);
  await sleep(250);
  check((await frame.locator(".dana-stat-value").first().innerText()) === expected7dAfterGhost.avgText, "primary refresh keeps data consistent");

  // Top-bar secondary Refresh shows its own spinner and re-queries.
  const topRefresh = frame.locator(".example-toolbar").getByRole("button", { name: "Refresh", exact: true });
  await topRefresh.click();
  const topRefreshLoading = () => frame.locator(".example-toolbar button.dana-button").evaluate((el) => el.classList.contains("is-loading"));
  await waitUntil(async () => (await topRefreshLoading()) || (await frame.locator(".example-toolbar .dana-spinner").count()) > 0, "top-bar refresh spinner", 2500);
  check((await frame.locator(".example-toolbar .dana-spinner").count()) > 0, "toolbar Refresh button shows the Spinner while loading");
  await waitUntil(async () => !(await topRefreshLoading()) && (await frame.locator(".example-toolbar .dana-spinner").count()) === 0, "top-bar refresh completion", 4000);
  await sleep(250);
  check((await frame.locator(".recharts-surface").count()) >= 4, "all charts present after top-bar refresh");

  // Secondary reset button restores defaults.
  await frame.locator(".example-toolbar").getByRole("button", { name: "24 hours", exact: true }).click();
  await waitForStats("24h", "all");
  await frame.locator(".example-toolbar select").selectOption("macos");
  await waitForStats("24h", "macos");
  await playgroundCard.locator(".demo-inset").getByRole("button", { name: "Reset view", exact: true }).click();
  await waitForStats("7d", "all");
  check((await frame.locator(".example-toolbar select").inputValue()) === "all", "Reset view restores platform=all");
  check((await frame.locator(".example-toolbar").locator(".dana-segment.is-active").innerText()) === "7 days", "Reset view restores 7 days");
  check((await tableCard.locator("tbody tr").count()) === 8, "Reset view restores table rows");
  check((await playgroundCard.locator(".demo-inset").count()) === 1, "Reset view restores playground Ready");

  section("Browser: per-event-type header items + built-in trivial data browser (no dropdown)");
  check((await page.locator(".dana-host-data-button").count()) === 0, "header has no Data dropdown; event types are direct header items");
  await page.locator(".dana-host-nav").getByRole("link", { name: "FPS Sample", exact: true }).click();
  await waitUntil(async () => new URL(page.url()).pathname === `${dashboardPath}/data/fps_sample`, "navigate to fps_sample data browser");
  check(new URL(page.url()).hash === `#k=${readToken}`, "header item navigation preserves the fragment read token");
  check((await page.locator("iframe.dana-host-frame").count()) === 0, "data browser replaces the dashboard iframe");
  await page.locator(".dana-host-toolbar").waitFor({ timeout: 5000 });
  check((await page.locator(".dana-host-header").count()) === 1, "header stays visible in the data browser");
  check((await page.locator(".dana-host-app-name").textContent()) === "Atlas Arcade", "header keeps the application branding in the data browser");
  check((await page.locator(".dana-host-theme").count()) === 1, "header theme toggle stays available in the data browser");
  check((await page.locator(".dana-host-event-link.is-active").innerText()) === "FPS Sample", "header marks the active display-name item");
  check(!(await page.locator(".dana-host-nav-link").first().evaluate((el) => el.classList.contains("is-active"))), "Dashboard item is not active in a data browser");
  check((await page.locator(".dana-page-title").innerText()) === "FPS Sample", "data browser title uses the schema display name");
  check((await page.locator(".dana-eyebrow").textContent()).includes("fps_sample") && (await page.locator(".dana-eyebrow").textContent()).includes("schema revision 1"), "data browser eyebrow keeps the raw event type key and schema revision");
  check((await page.locator(".dana-host-toolbar select").count()) === 0, "data browser toolbar has no event-type Select; header navigation switches types");
  const dataSearch = page.locator(".dana-host-toolbar input[type=search]");
  check((await dataSearch.count()) === 1 && (await dataSearch.getAttribute("aria-label")) === "Search FPS Sample records", "data browser has a search field for this event type");

  const dataTable = page.locator(".dana-host-table");
  const pageInfo = page.locator(".dana-host-page-info");
  const prevButton = page.locator(".dana-host-pagination-buttons").getByRole("button", { name: "Previous", exact: true });
  const nextButton = page.locator(".dana-host-pagination-buttons").getByRole("button", { name: "Next", exact: true });
  await waitUntil(async () => (await dataTable.locator("tbody tr").count()) === 25, "fps_sample data browser rows", 10_000);
  check((await dataTable.locator("tbody tr").count()) === 25, "data browser shows 25 rows per page");
  check((await page.locator(".dana-host-delete-button").count()) === 25, "each data row exposes a Delete action");
  const dataHeaderText = await dataTable.locator("thead").innerText();
  for (const col of ["occurred_at", "device_id", "fps", "platform", "level", "gpu_tier", "frame_drop", "event_id", "actions"]) {
    check(dataHeaderText.includes(col), `fps_sample data browser has column ${col}`);
  }
  const fpsTotal = initialCounts.fps_sample;
  await waitUntil(async () => (await pageInfo.innerText()) === `Rows 1–25 of ${fpsTotal} · page 1 of 5`, "fps_sample page 1 info");
  const firstRowText = await dataTable.locator("tbody tr").first().innerText();
  check(await prevButton.isDisabled(), "Previous is disabled on the first page");
  check(await nextButton.isEnabled(), "Next is enabled when more rows exist");
  await nextButton.click();
  await waitUntil(async () => (await pageInfo.innerText()) === `Rows 26–50 of ${fpsTotal} · page 2 of 5`, "fps_sample page 2 info");
  await waitUntil(async () => (await dataTable.locator("tbody tr").first().innerText()) !== firstRowText, "page 2 shows different rows");
  check((await dataTable.locator("tbody tr").count()) === 25, "page 2 shows 25 rows");
  check(await prevButton.isEnabled(), "Previous is enabled on page 2");
  await prevButton.click();
  await waitUntil(async () => (await pageInfo.innerText()) === `Rows 1–25 of ${fpsTotal} · page 1 of 5`, "return to fps_sample page 1");
  await page.locator(".dana-host-main").evaluate((el) => el.scrollTo(0, 0));
  await sleep(250);
  await screenshot(page, "example-data-browser.png");

  // Header event items switch types; the active item and title follow.
  await page.locator(".dana-host-nav").getByRole("link", { name: "Session Complete", exact: true }).click();
  await waitUntil(async () => new URL(page.url()).pathname === `${dashboardPath}/data/session_complete`, "switch to session_complete data browser");
  await waitUntil(async () => (await page.locator(".dana-page-title").innerText()) === "Session Complete", "session_complete browser title");
  check((await page.locator(".dana-host-event-link.is-active").innerText()) === "Session Complete", "header active item follows header navigation");
  const sessionTotal = initialCounts.session_complete;
  await waitUntil(async () => (await pageInfo.innerText()) === `Rows 1–25 of ${sessionTotal} · page 1 of 2`, "session_complete page 1 info");
  const sessionHeaderText = await dataTable.locator("thead").innerText();
  for (const col of ["started_at", "region", "is_premium", "duration_ms", "completed"]) {
    check(sessionHeaderText.includes(col), `session_complete data browser has column ${col}`);
  }
  await nextButton.click();
  await waitUntil(async () => (await pageInfo.innerText()) === "Rows 26–28 of 28 · page 2 of 2", "session_complete page 2 info");
  check((await dataTable.locator("tbody tr").count()) === 3, "last page shows the remaining 3 session rows");
  check(await nextButton.isDisabled(), "Next is disabled on the last page");

  // Header event item opens the payload-free event type; its browser has only metadata + actions.
  await page.locator(".dana-host-nav").getByRole("link", { name: "Health Ping", exact: true }).click();
  await waitUntil(async () => (await page.locator(".dana-page-title").innerText()) === "Health Ping", "health_ping browser title");
  await waitUntil(async () => (await pageInfo.innerText()) === "Rows 1–10 of 10 · page 1 of 1", "health_ping page info");
  check((await page.locator(".dana-host-event-link.is-active").innerText()) === "Health Ping", "header marks health_ping active");
  check((await dataTable.locator("tbody tr").count()) === 10, "health_ping data browser shows 10 records");
  const pingHeaderText = await dataTable.locator("thead").innerText();
  check(pingHeaderText.includes("occurred_at") && pingHeaderText.includes("device_id") && pingHeaderText.includes("event_id"), "payload-free browser shows metadata columns");
  check(!pingHeaderText.includes("fps") && !pingHeaderText.includes("gpu_tier"), "payload-free browser has no payload field columns");
  check(await nextButton.isDisabled(), "single-page data browser disables Next");

  // Header Dashboard item returns to the default main dashboard, keeping the token.
  await page.locator(".dana-host-nav").getByRole("link", { name: "Dashboard", exact: true }).click();
  await waitUntil(async () => new URL(page.url()).pathname === dashboardPath, "Dashboard item returns to the main dashboard");
  check(new URL(page.url()).hash === `#k=${readToken}`, "token is preserved after Dashboard item");
  frame = await waitForDashboardFrame(page);
  await waitUntil(async () => (await frame.locator(".dana-stat-value").first().textContent()) === expected7d.avgText, "dashboard stats after returning via Dashboard item");
  check(await page.locator(".dana-host-nav-link").first().evaluate((el) => el.classList.contains("is-active")), "Dashboard item is active again");
  check((await page.locator(".dana-host-event-link.is-active").count()) === 0, "no event item is active on the dashboard");

  // The application name in the header also reaches the default dashboard.
  await page.locator(".dana-host-nav").getByRole("link", { name: "FPS Sample", exact: true }).click();
  await waitUntil(async () => new URL(page.url()).pathname === `${dashboardPath}/data/fps_sample`, "open fps_sample from header again");
  await page.locator(".dana-host-brand").click();
  await waitUntil(async () => new URL(page.url()).pathname === dashboardPath, "app branding returns to the main dashboard");
  check(new URL(page.url()).hash === `#k=${readToken}`, "token is preserved when returning via app branding");
  frame = await waitForDashboardFrame(page);
  await waitUntil(async () => (await frame.locator(".dana-stat-value").first().textContent()) === expected7d.avgText, "dashboard stats after returning via app branding");

  check(consoleErrors.length === 0, `browser console/page/request errors: ${JSON.stringify(consoleErrors)}`);
  check(externalRequests.length === 0, `browser external requests: ${JSON.stringify(externalRequests)}`);
  await context.close();

  check(consoleErrors.length === 0, `browser console/page/request errors: ${JSON.stringify(consoleErrors)}`);
  check(externalRequests.length === 0, `external requests were attempted: ${JSON.stringify(externalRequests)}`);
  await context.close();

  section("Browser: missing-token states (dashboard frame + data browser), mobile layout + data browser");
  const blankContext = await browser.newContext({ viewport: { width: 1280, height: 900 }, colorScheme: "light" });
  const blankPage = await blankContext.newPage();
  await blankPage.goto(`${baseUrl}${dashboardPath}`, { waitUntil: "networkidle", timeout: 30_000 });
  const blankFrame = blankPage.frameLocator("iframe.dana-host-frame");
  await blankFrame.locator(".dana-error").first().waitFor({ timeout: 5000 });
  const blankFrameText = await blankFrame.locator("body").innerText();
  check(blankFrameText.includes("No dashboard read token"), "dashboard frame surfaces missing_token guidance");
  check((await blankFrame.locator(".dana-error").count()) >= 4, "each dashboard data card shows its error state without a token");
  check((await blankPage.locator(".dana-host-event-link").count()) === 0, "no event type header items are shown without a token/schema");
  check((await blankPage.locator(".dana-host-brand").count()) === 1 && (await blankPage.locator(".dana-host-theme").count()) === 1, "header branding and theme toggle remain present without a token");
  await blankPage.goto(`${baseUrl}${dashboardPath}/data/fps_sample`, { waitUntil: "networkidle", timeout: 30_000 });
  await blankPage.locator(".dana-host-main .dana-error").waitFor({ timeout: 5000 });
  const blankDataText = await blankPage.locator(".dana-host-main").innerText();
  check(blankDataText.includes("No dashboard read token"), "data browser surfaces missing_token guidance without a token");
  check((await blankPage.locator(".dana-host-header").count()) === 1, "header remains present on the missing-token data browser");
  await blankContext.close();

  const mobileContext = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 1, colorScheme: "light", isMobile: true });
  const mobilePage = await mobileContext.newPage();
  const { consoleErrors: mobileErrors, externalRequests: mobileExternal } = watchPage(mobilePage, baseUrl);
  await mobilePage.goto(dashboardUrl, { waitUntil: "networkidle", timeout: 30_000 });
  const mobileFrame = await waitForDashboardFrame(mobilePage);
  const hostMetrics = await mobilePage.evaluate(() => ({ scrollWidth: document.documentElement.scrollWidth, innerWidth: window.innerWidth }));
  const frameMetrics = await mobileFrame.locator("html").evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth,
    clientWidth: document.documentElement.clientWidth,
    offenders: [...document.querySelectorAll("*")]
      .map((el) => ({ el, rect: el.getBoundingClientRect() }))
      .filter(({ rect }) => rect.right > window.innerWidth + 1)
      .slice(0, 8)
      .map(({ el, rect }) => `${el.tagName}.${typeof el.className === "string" ? el.className : el.className?.baseVal ?? ""} right=${Math.round(rect.right)} w=${Math.round(rect.width)}`),
  }));
  const hostOverflow = hostMetrics.scrollWidth > hostMetrics.innerWidth + 1;
  const frameOverflow = frameMetrics.scrollWidth > frameMetrics.innerWidth + 1;
  check(!hostOverflow && !frameOverflow, `mobile layout avoids horizontal overflow in host (${JSON.stringify(hostMetrics)}) and dashboard frame (${JSON.stringify(frameMetrics)})`);
  check((await mobileFrame.locator(".dana-stat-value").count()) === 4, "mobile keeps the four stat cards");
  check((await mobilePage.locator(".dana-host-app-name").innerText()) === "Atlas Arcade", "mobile header always shows the application branding");
  check(await mobilePage.locator(".dana-host-theme").isVisible(), "mobile header keeps the system theme toggle");
  check((await mobilePage.locator(".dana-host-event-link").count()) === 5, "mobile header keeps every event type item");
  await screenshot(mobilePage, "example-mobile.png");
  await mobilePage.locator(".dana-host-nav").getByRole("link", { name: "FPS Sample", exact: true }).click();
  await waitUntil(async () => (await mobilePage.locator(".dana-host-table tbody tr").count()) === 25, "mobile data browser rows", 10_000);
  check((await mobilePage.locator(".dana-host-event-link.is-active").innerText()) === "FPS Sample", "mobile header marks the active event item");
  const dataOverflow = await mobilePage.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
  check(!dataOverflow, "mobile data browser avoids horizontal page overflow (table scrolls in its card)");
  check((await mobilePage.locator(".dana-host-table tbody tr").count()) === 25, "mobile data browser renders 25 rows");
  await screenshot(mobilePage, "example-data-browser-mobile.png");
  check(mobileErrors.length === 0, `mobile console errors: ${JSON.stringify(mobileErrors)}`);
  check(mobileExternal.length === 0, `mobile external requests: ${JSON.stringify(mobileExternal)}`);
  await mobileContext.close();

  // ---------------------------------------------------------------------------
  // 7. Compatible schema update (revision 2)
  // ---------------------------------------------------------------------------
  section("Schema v2 (compatible): add optional field + loosen max; keep every event");
  const schemaV2 = structuredClone(schemaV1);
  schemaV2.events.fps_sample.fields.fps.max = 700;
  schemaV2.events.session_complete.fields.network_region = { type: "string", max_length: 32, description: "Optional network region." };
  const preview2 = await expectStatus(await api("POST", `/v1/admin/apps/${appId}/schema/preview`, { token: masterKey, body: { base_revision: 1, schema: schemaV2 } }), 200, "preview v2");
  check(preview2.json.breaking === false, "compatible changes are not breaking");
  check(preview2.json.events_kept === initialEvents.length && preview2.json.events_purged === 0, "compatible preview keeps all stored events");
  check(preview2.json.events.fps_sample.change === "compatible" && preview2.json.events.session_complete.change === "compatible", "compatible event classifications");
  const fpsChanges = preview2.json.events.fps_sample.changes;
  check(fpsChanges.some((ch) => ch.field === "fps" && ch.change === "max_loosened" && ch.breaking === false), "loosening max is compatible");
  const sessionChanges = preview2.json.events.session_complete.changes;
  check(sessionChanges.some((ch) => ch.field === "network_region" && ch.change === "field_added" && ch.breaking === false), "adding optional field is compatible");
  const apply2 = await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 1, schema: schemaV2 } }), 200, "apply v2");
  check(apply2.json.revision === 2 && apply2.json.breaking === false && apply2.json.events_kept === initialEvents.length && apply2.json.events_purged === 0, "revision 2 applied, all events kept, no confirmation needed");

  // A value allowed only after loosening: fps 650 (old max was 600). This event has no gpu_tier, so it survives v3.
  const compatEvent = {
    id: "compat.fps.650",
    type: "fps_sample",
    device_id: "device-compat",
    occurred_at: new Date(now.getTime() - 9 * DAY - 2 * HOUR).toISOString(),
    data: { fps: 650, platform: "web" },
  };
  const compatResult = await client.ingestOne(compatEvent);
  check(compatResult.status === "accepted" && compatResult.event_id, "fps 650 accepted after max loosened to 700");
  check(compatResult.code === undefined, "compatible client event has no rejection code");
  idMap.set(compatEvent.id, compatResult.event_id);
  // Optional new field accepted on a fresh session; no gpu_tier/health_ping impact.
  const compatSession = {
    id: "compat.session.network",
    type: "session_complete",
    device_id: "device-compat",
    occurred_at: new Date(now.getTime() - 20 * 60_000).toISOString(),
    data: {
      session_id: "sess-compat-network",
      duration_ms: 61000,
      completed: true,
      started_at: new Date(now.getTime() - 21 * 60_000).toISOString(),
      network_region: "eu-west",
    },
  };
  const compatSessionResult = await client.ingestOne(compatSession);
  check(compatSessionResult.status === "accepted" && compatSessionResult.event_id, "optional network_region accepted");
  idMap.set(compatSession.id, compatSessionResult.event_id);
  const allEventsV2 = [...initialEvents, compatEvent, compatSession];

  // ---------------------------------------------------------------------------
  // 8. Breaking schema update (revision 3): remove gpu_tier + health_ping
  // ---------------------------------------------------------------------------
  section("Schema v3 (breaking): preview, confirmation gate, exact purge");
  const schemaV3 = structuredClone(schemaV2);
  delete schemaV3.events.fps_sample.fields.gpu_tier;
  delete schemaV3.events.health_ping;
  const gpuTierEvents = allEventsV2.filter((e) => e.type === "fps_sample" && e.data.gpu_tier !== undefined);
  const purgeEvents = new Set([...gpuTierEvents, ...allEventsV2.filter((e) => e.type === "health_ping")].map((e) => e.id));
  const keptEventsV3 = allEventsV2.filter((e) => !purgeEvents.has(e.id));
  const expectedKept = keptEventsV3.length;
  const expectedPurged = purgeEvents.size;
  check(expectedPurged > 0 && expectedKept > 0, `dataset has both purge and keep candidates (${expectedKept} kept / ${expectedPurged} purged)`);

  const preview3 = await expectStatus(await api("POST", `/v1/admin/apps/${appId}/schema/preview`, { token: masterKey, body: { base_revision: 2, schema: schemaV3 } }), 200, "preview v3");
  check(preview3.json.breaking === true && preview3.json.next_revision === 3, "breaking preview flagged");
  check(preview3.json.events_kept === expectedKept && preview3.json.events_purged === expectedPurged, `preview totals ${preview3.json.events_kept}/${preview3.json.events_purged} vs expected ${expectedKept}/${expectedPurged}`);
  check(preview3.json.events.health_ping.change === "removed" && preview3.json.events.health_ping.events_kept === 0 && preview3.json.events.health_ping.events_purged === 10, "removed event type preview counts all pings");
  const fpsPreview3 = preview3.json.events.fps_sample;
  check(fpsPreview3.change === "breaking" && fpsPreview3.changes.some((ch) => ch.field === "gpu_tier" && ch.change === "field_removed" && ch.breaking === true), "removed field is breaking");
  check(fpsPreview3.events_purged === gpuTierEvents.length && fpsPreview3.events_kept === allEventsV2.filter((e) => e.type === "fps_sample").length - gpuTierEvents.length, "fps purge counts match generated gpu_tier events");
  for (const untouched of ["session_complete", "purchase", "error_report"]) {
    check(preview3.json.events[untouched].change === "compatible" && preview3.json.events[untouched].events_purged === 0, `${untouched} untouched and kept`);
  }

  const gated = await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 2, schema: schemaV3 } }), 409, "apply v3 without confirmation");
  expectErrorCode(gated, "breaking_change_requires_confirmation", "apply v3 without confirmation");
  check(gated.json.error.details.breaking === true && gated.json.error.details.events_purged === expectedPurged && gated.json.error.details.events_kept === expectedKept, "confirmation error carries full preview details");
  const healthStillThere = await expectStatus(await query({ op: "summary", event: "health_ping", range: rangeStr, metrics: [{ op: "count" }] }), 200, "disabled apply did not purge");
  approx(valueOf(healthStillThere, "count"), 10, "no purge happened before confirmation");

  const apply3 = await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 2, schema: schemaV3, allow_breaking: true } }), 200, "apply v3 confirmed");
  check(apply3.json.revision === 3 && apply3.json.breaking === true, "revision 3 applied");
  check(apply3.json.events_kept === expectedKept && apply3.json.events_purged === expectedPurged, `apply v3 counts ${apply3.json.events_kept}/${apply3.json.events_purged}, expected ${expectedKept}/${expectedPurged}`);
  check(apply3.json.events.health_ping.events_purged === 10 && apply3.json.events.health_ping.change === "removed", "apply counts removed event type");
  const fpsAfter = expectedFpsStats(keptEventsV3, rangeAll);
  const summaryAfter = await expectStatus(
    await query({
      op: "summary",
      event: "fps_sample",
      range: rangeStr,
      metrics: [{ op: "count" }, { op: "avg", field: "fps", as: "avg_fps" }],
    }),
    200,
    "summary after purge",
  );
  approx(valueOf(summaryAfter, "count"), fpsAfter.count, "post-purge fps count");
  approx(valueOf(summaryAfter, "avg_fps"), fpsAfter.avg, "post-purge fps avg");
  check(summaryAfter.json.schema_revision === 3, "post-purge queries report revision 3");
  expectErrorCode(await expectStatus(await query({ op: "summary", event: "health_ping", range: rangeStr, metrics: [{ op: "count" }] }), 422, "query removed event"), "invalid_query", "query removed event");
  expectErrorCode(await expectStatus(await query({ op: "summary", event: "fps_sample", range: rangeStr, filters: [{ field: "gpu_tier", op: "eq", value: "high" }], metrics: [{ op: "count" }] }), 422, "query removed field"), "invalid_query", "query removed field");

  section("Stale clients are alerted: schema_outdated + event_type_removed");
  const staleFps = {
    id: "stale.fps",
    type: "fps_sample",
    device_id: "device-old-build",
    occurred_at: new Date(now.getTime() - 5 * 60_000).toISOString(),
    data: { fps: 55, platform: "windows", gpu_tier: "high" },
  };
  const staleFpsResult = await client.ingestOne(staleFps);
  check(staleFpsResult.status === "rejected" && staleFpsResult.code === "schema_outdated", `old fps shape -> schema_outdated, got ${staleFpsResult.code}`);
  check(staleFpsResult.details?.current_revision === 3 && staleFpsResult.details?.hint, "schema_outdated includes current revision + hint");
  const staleIssue = (staleFpsResult.details?.issues ?? []).find((i) => i.field === "data.gpu_tier" && i.code === "unknown_field");
  check(Boolean(staleIssue), "schema_outdated lists data.gpu_tier/unknown_field");
  const stalePing = { id: "stale.ping", type: "health_ping", device_id: "device-old-build", occurred_at: new Date(now.getTime() - 5 * 60_000).toISOString(), data: {} };
  const stalePingResult = await client.ingestOne(stalePing);
  check(stalePingResult.status === "rejected" && stalePingResult.code === "event_type_removed" && stalePingResult.details?.current_revision === 3, `removed type -> event_type_removed, got ${stalePingResult.code}`);
  const schema3 = await client.schema();
  check(schema3.revision === "3" && schema3.etag === '"schema-3"' && !("health_ping" in schema3.body.schema.events), "public schema now revision 3 without health_ping");

  // ---------------------------------------------------------------------------
  // 9. Dashboard + header data browsers survive the breaking change
  // ---------------------------------------------------------------------------
  section("Browser: dashboard still works after breaking purge, reports revision 3; data browser drops removed type");
  const contextAfter = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1, colorScheme: "light" });
  const pageAfter = await contextAfter.newPage();
  const { consoleErrors: afterErrors, externalRequests: afterExternal } = watchPage(pageAfter, baseUrl);
  await pageAfter.goto(dashboardUrl, { waitUntil: "networkidle", timeout: 30_000 });
  const afterFrame = await waitForDashboardFrame(pageAfter);
  const expectedAfter = expectedDashboardStats(keptEventsV3, now, "7d", "all");
  await waitUntil(async () => (await afterFrame.locator(".dana-footer").innerText()).includes("schema revision 3"), "footer reports schema revision 3");
  check((await afterFrame.locator(".dana-error").count()) === 0, "no errors after breaking purge");
  check((await afterFrame.locator(".dana-stat-value").allInnerTexts()).join("|") === [expectedAfter.avgText, expectedAfter.p95Text, expectedAfter.sessionsText, expectedAfter.revenueText].join("|"), "dashboard stats reflect kept events after purge");
  check((await pageAfter.locator(".dana-host-rev").textContent()).trim() === "schema v3", "header revision badge shows schema v3");

  // The header now lists only the four remaining event types as direct items.
  check((await pageAfter.locator(".dana-host-app-name").textContent()) === "Atlas Arcade", "header branding stays after breaking update");
  check((await pageAfter.locator(".dana-host-theme").count()) === 1, "header theme toggle stays after breaking update");
  check((await pageAfter.locator(".dana-host-event-link").count()) === 4, "header lists only the four remaining event types");
  check((await pageAfter.locator(".dana-host-event-link").allInnerTexts()).join("|") === "Error Report|FPS Sample|Purchase|Session Complete", "removed event type disappears from the header; remaining items keep their display names");

  // A data browser URL for the removed type shows an explicit not-found state (no request errors).
  await pageAfter.goto(`${baseUrl}${dashboardPath}/data/health_ping#k=${readToken}`, { waitUntil: "networkidle", timeout: 30_000 });
  await pageAfter.locator(".dana-empty").waitFor({ timeout: 5000 });
  const removedBrowserText = await pageAfter.locator(".dana-host-main").innerText();
  check(removedBrowserText.includes("Event type not found") && removedBrowserText.includes("health_ping"), "removed event type data browser shows Event type not found");
  check(removedBrowserText.includes("schema revision 3"), "removed-type state names schema revision 3");
  check((await pageAfter.locator(".dana-host-event-link").count()) === 4, "header still lists the four valid types on a removed-type URL");

  // Surviving fps_sample browser via header item: data and columns follow revision 3.
  await pageAfter.locator(".dana-host-nav").getByRole("link", { name: "FPS Sample", exact: true }).click();
  await waitUntil(async () => (await pageAfter.locator(".dana-page-title").innerText()) === "FPS Sample", "fps_sample browser after purge");
  check((await pageAfter.locator(".dana-host-event-link.is-active").innerText()) === "FPS Sample", "header marks fps_sample active after purge");
  const keptFpsTotal = keptEventsV3.filter((e) => e.type === "fps_sample").length;
  check(keptFpsTotal < initialCounts.fps_sample, "purge reduced the fps_sample data browser total");
  await waitUntil(async () => (await pageAfter.locator(".dana-host-page-info").innerText()).includes(`of ${keptFpsTotal}`), "data browser total after purge");
  check((await pageAfter.locator(".dana-host-table tbody tr").count()) === 25, "post-purge data browser renders its first page of rows");
  const afterHeaderText = await pageAfter.locator(".dana-host-table thead").innerText();
  check(!afterHeaderText.includes("gpu_tier") && afterHeaderText.includes("frame_drop") && afterHeaderText.includes("actions"), "data browser columns follow the revision 3 schema (no gpu_tier)");

  // Header Dashboard item returns to the main dashboard, still revision 3 with the kept dataset.
  await pageAfter.locator(".dana-host-nav").getByRole("link", { name: "Dashboard", exact: true }).click();
  await waitUntil(async () => new URL(pageAfter.url()).pathname === dashboardPath, "Dashboard item after purge");
  const afterFrame2 = await waitForDashboardFrame(pageAfter);
  await waitUntil(async () => (await afterFrame2.locator(".dana-footer").innerText()).includes("schema revision 3"), "footer reports revision 3 after returning");
  check((await afterFrame2.locator(".dana-error").count()) === 0, "dashboard reloads cleanly after data browser visit");
  check((await afterFrame2.locator(".dana-stat-value").allInnerTexts()).join("|") === [expectedAfter.avgText, expectedAfter.p95Text, expectedAfter.sessionsText, expectedAfter.revenueText].join("|"), "dashboard stats after returning from post-purge data browser");
  check(afterErrors.length === 0, `console errors after breaking update: ${JSON.stringify(afterErrors)}`);
  check(afterExternal.length === 0, `external requests after breaking update: ${JSON.stringify(afterExternal)}`);
  await contextAfter.close();

  // Fresh revision-3 event (no gpu_tier) + token rotation.
  section("Revision 3 writes, token rotation, disable/enable, public-key rotation");
  const freshEvent = {
    id: "fresh.fps.v3",
    type: "fps_sample",
    device_id: "device-fresh",
    occurred_at: new Date(now.getTime() - 25 * 60_000).toISOString(),
    data: { fps: 90, platform: "web", level: "level-v3" },
  };
  const freshResult = await client.ingestOne(freshEvent);
  check(freshResult.status === "accepted" && freshResult.event_id, "new shape accepted on revision 3");
  idMap.set(freshEvent.id, freshResult.event_id);
  const finalEvents = [...keptEventsV3, freshEvent];

  const rotated = await expectStatus(await api("POST", `/v1/admin/apps/${appId}/dashboard/rotate-token`, { token: masterKey }), 200, "rotate token");
  const rotatedDash = rotated.json.dashboard;
  const newToken = rotatedDash.token;
  const newUrl = rotatedDash.url;
  check(newToken !== readToken && rotatedDash.version === 1 && rotatedDash.id === dashboardId, "rotation returns new token, same dashboard/version");
  check(newUrl === `${baseUrl}${dashboardPath}#k=${newToken}`, "rotated URL uses new fragment token");
  expectErrorCode(await expectStatus(await api("POST", "/v1/query", { token: readToken, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 401, "old token after rotation"), "invalid_read_token", "old token after rotation");
  await expectStatus(await api("POST", "/v1/query", { token: newToken, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 200, "new token after rotation");
  readToken = newToken;
  dashboardUrl = newUrl;

  // Updated dashboard HTML without token rotation: old link stays valid, token is omitted from the response.
  const updatedHtml = dashboardHtml.replace("Complete example app", "Complete example app · v2");
  const updated = await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/dashboard`, { token: masterKey, body: { html: updatedHtml } }), 200, "update dashboard without rotation");
  check(updated.json.dashboard.version === 2 && updated.json.dashboard.token === undefined && updated.json.dashboard.url === undefined, "update without rotation preserves token, omits token/url");
  await expectStatus(await api("POST", "/v1/query", { token: readToken, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 200, "existing token still valid after HTML update");

  section("Browser: rotated link + updated HTML inside host frame render final kept dataset");
  const contextFinal = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1, colorScheme: "light" });
  const pageFinal = await contextFinal.newPage();
  const { consoleErrors: finalErrors, externalRequests: finalExternal } = watchPage(pageFinal, baseUrl);
  await pageFinal.goto(dashboardUrl, { waitUntil: "networkidle", timeout: 30_000 });
  const finalFrame = await waitForDashboardFrame(pageFinal);
  const expectedFinal = expectedDashboardStats(finalEvents, now, "7d", "all");
  check((await pageFinal.locator(".dana-host-app-name").textContent()) === "Atlas Arcade", "rotated host link renders header with app name");
  check((await pageFinal.locator(".dana-host-rev").textContent()).trim() === "schema v3", "rotated link header shows schema v3");
  check((await finalFrame.locator(".dana-eyebrow").textContent()).includes("v2"), "updated dashboard HTML is served inside the frame");
  check((await finalFrame.locator(".dana-error").count()) === 0, "rotated-link dashboard loads without errors");
  check((await finalFrame.locator(".dana-stat-value").first().innerText()) === expectedFinal.avgText, "final dashboard avg FPS includes fresh revision-3 event");
  check(finalErrors.length === 0, `final browser errors: ${JSON.stringify(finalErrors)}`);
  check(finalExternal.length === 0, `final external requests: ${JSON.stringify(finalExternal)}`);
  await contextFinal.close();

  // Admin/read/write lifecycle checks.
  await expectStatus(await api("PATCH", `/v1/admin/apps/${appId}`, { token: masterKey, body: { status: "disabled" } }), 200, "disable app");
  expectErrorCode(await expectStatus(await api("POST", "/v1/query", { token: readToken, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 403, "query disabled app"), "app_disabled", "query disabled app");
  expectErrorCode(await expectStatus(await api("GET", "/v1/dashboard/schema", { token: readToken }), 403, "dashboard schema disabled app"), "app_disabled", "dashboard schema disabled app");
  let disabledIngestError = null;
  try {
    await client.ingestOne({ ...freshEvent, id: "disabled.attempt" });
  } catch (err) {
    disabledIngestError = err;
  }
  check(disabledIngestError?.status === 403 && disabledIngestError?.code === "app_disabled", `ingest disabled app -> app_disabled 403, got ${disabledIngestError?.status}/${disabledIngestError?.code}`);
  await expectStatus(await api("PATCH", `/v1/admin/apps/${appId}`, { token: masterKey, body: { status: "active" } }), 200, "re-enable app");
  await expectStatus(await api("POST", "/v1/query", { token: readToken, body: { op: "summary", event: "fps_sample", metrics: [{ op: "count" }] } }), 200, "query re-enabled app");

  const rotatedKey = await expectStatus(await api("POST", `/v1/admin/apps/${appId}/public-key/rotate`, { token: masterKey }), 200, "rotate public key");
  const nextPublicKey = rotatedKey.json.app.public_key;
  check(nextPublicKey !== publicKey && nextPublicKey.startsWith("dpk_"), "new public key returned");
  expectErrorCode(await expectStatus(await api("GET", "/v1/schema", { token: publicKey }), 401, "old public key"), "invalid_public_key", "old public key");
  const nextClient = new AtlasArcadeClient({ baseUrl, publicKey: nextPublicKey });
  const nextSchema = await nextClient.schema();
  check(nextSchema.status === 200 && nextSchema.revision === "3", "new public key reads schema revision 3");
  const nextEvent = await nextClient.ingestOne({
    id: "next.key.ping",
    type: "fps_sample",
    device_id: "device-next-key",
    occurred_at: new Date(now.getTime() - 30 * 60_000).toISOString(),
    data: { fps: 75, platform: "linux" },
  });
  check(nextEvent.status === "accepted", "new public key can ingest");

  section("Browser: built-in data browser search + delete (search across fields, confirm, row removal)");
  const searchContext = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1, colorScheme: "light" });
  const searchPage = await searchContext.newPage();
  const { consoleErrors: searchErrors, externalRequests: searchExternal } = watchPage(searchPage, baseUrl);
  const beforeDeleteCount = valueOf(
    await expectStatus(await query({ op: "summary", event: "fps_sample", range: { all: true }, metrics: [{ op: "count" }] }), 200, "fps count before delete"),
    "count",
  );
  await searchPage.goto(`${baseUrl}${dashboardPath}/data/fps_sample#k=${readToken}`, { waitUntil: "networkidle", timeout: 15000 });
  await searchPage.locator(".dana-host-toolbar").waitFor({ timeout: 10000 });
  const searchInput = searchPage.getByRole("searchbox", { name: "Search FPS Sample records" });
  const searchInfo = searchPage.locator(".dana-host-page-info");
  const searchTable = searchPage.locator(".dana-host-table");
  await waitUntil(async () => (await searchTable.locator("tbody tr").count()) === Math.min(25, beforeDeleteCount), "data browser rows before search", 10000);
  check((await searchTable.locator("tbody tr").count()) === Math.min(25, beforeDeleteCount), "data browser opens with all current rows");
  check((await searchPage.locator(".dana-host-toolbar .dana-search").count()) === 1, "search control is part of the data panel toolbar");
  check((await searchPage.locator(".dana-host-header .dana-host-theme").count()) === 1, "theme toggle remains in the system header, not the data toolbar");

  await searchInput.fill("level-v3");
  await searchInput.press("Enter");
  await waitUntil(async () => (await searchInfo.innerText()) === "Rows 1–1 of 1 · page 1 of 1", "search level-v3 narrows to one record");
  check((await searchTable.locator("tbody tr").count()) === 1, "search result has one row");
  const searchedRow = searchTable.locator("tbody tr").first();
  const searchedRowText = await searchedRow.innerText();
  check(searchedRowText.includes("device-fresh") && searchedRowText.includes("level-v3") && searchedRowText.includes("90"), "search matches a payload field value and shows the matching record");
  check((await searchedRow.locator(".dana-host-delete-button").count()) === 1, "each result row exposes its own Delete action");

  await searchedRow.locator(".dana-host-delete-button").click();
  await searchPage.locator(".dana-host-modal").waitFor({ timeout: 3000 });
  const modalText = await searchPage.locator(".dana-host-modal").innerText();
  check(modalText.includes("Delete this FPS Sample record?") && modalText.includes("cannot be undone"), "delete confirmation names the event type display name and warns it is permanent");
  await searchPage.getByRole("button", { name: "Cancel", exact: true }).click();
  await waitUntil(async () => (await searchPage.locator(".dana-host-modal").count()) === 0, "Cancel closes delete confirmation");
  check((await searchTable.locator("tbody tr").count()) === 1, "Cancel keeps the matching record");
  const countAfterCancel = valueOf(
    await expectStatus(await query({ op: "summary", event: "fps_sample", range: { all: true }, metrics: [{ op: "count" }] }), 200, "count after cancel"),
    "count",
  );
  check(countAfterCancel === beforeDeleteCount, "Cancel does not delete data");

  await searchedRow.locator(".dana-host-delete-button").click();
  await searchPage.locator(".dana-host-modal").waitFor({ timeout: 3000 });
  await searchPage.getByRole("button", { name: "Delete permanently", exact: true }).click();
  await waitUntil(async () => (await searchPage.locator(".dana-host-modal").count()) === 0, "Delete permanently closes the dialog");
  await waitUntil(async () => (await searchPage.locator(".dana-host-page-info").innerText()) === "No matching records", "deleted search result becomes empty");
  check((await searchTable.locator(".dana-empty").count()) === 1 && (await searchTable.locator(".dana-empty").innerText()).includes("No records match this search"), "empty-search state is shown after deleting the only match");
  check((await searchInput.inputValue()) === "level-v3", "search term stays in the field after deletion");
  const afterDeleteCount = valueOf(
    await expectStatus(await query({ op: "summary", event: "fps_sample", range: { all: true }, metrics: [{ op: "count" }] }), 200, "count after delete"),
    "count",
  );
  check(afterDeleteCount === beforeDeleteCount - 1, `delete removed exactly one record (${beforeDeleteCount} -> ${afterDeleteCount})`);
  const afterDeleteSearch = await expectStatus(
    await query({ op: "rows", event: "fps_sample", range: { all: true }, search: "level-v3", limit: 10 }),
    200,
    "search after delete",
  );
  check((afterDeleteSearch.json.data.rows ?? []).length === 0, "deleted record no longer appears in search results");
  const totalAfter = afterDeleteCount;
  const pagesAfter = Math.max(1, Math.ceil(totalAfter / 25));
  const rowsOnFirstPage = Math.min(25, totalAfter);
  await searchPage.getByRole("button", { name: "Clear search" }).click();
  await waitUntil(async () => (await searchInput.inputValue()) === "", "Clear search empties the field");
  await waitUntil(async () => (await searchPage.locator(".dana-host-page-info").innerText()) === `Rows 1–${rowsOnFirstPage} of ${totalAfter} · page 1 of ${pagesAfter}`, "clearing search restores the full data panel");
  check((await searchTable.locator("tbody tr").count()) === rowsOnFirstPage, "cleared search shows the unfiltered first page");
  check(!(await searchTable.locator("tbody").innerText()).includes("device-fresh"), "deleted row is gone from the unfiltered table");

  // Boolean fields are searchable as true/false; LIKE wildcards are treated literally.
  await searchInput.fill("true");
  await searchInput.press("Enter");
  // Only frame_drop=true events without gpu_tier survive schema v3; fresh/next-key events omit frame_drop.
  const expectedTrue = keptEventsV3.filter((e) => e.type === "fps_sample" && e.data.frame_drop === true).length;
  check(expectedTrue > 0, "surviving dataset has frame_drop=true rows for boolean search");
  await waitUntil(async () => (await searchInfo.innerText()).startsWith(`Rows 1–${Math.min(25, expectedTrue)} of ${expectedTrue} ·`), "boolean value search (true)");
  check((await searchTable.locator(".dana-host-cell-mono").filter({ hasText: "true" }).count()) > 0 || (await searchTable.locator("tbody .dana-badge").filter({ hasText: "true" }).count()) > 0, "boolean matches render as boolean badges");

  await searchInput.fill("%");
  await searchInput.press("Enter");
  await waitUntil(async () => (await searchInfo.innerText()) === "No matching records", "percent sign is treated literally in search");
  check((await searchTable.locator(".dana-empty").count()) === 1, "wildcard-like search shows the empty-search state");
  check(searchErrors.length === 0, `search/delete browser console errors: ${JSON.stringify(searchErrors)}`);
  check(searchExternal.length === 0, `search/delete external requests: ${JSON.stringify(searchExternal)}`);
  await searchContext.close();

  // Unsupported/invalid admin requests still fail cleanly.
  await expectStatus(await api("GET", "/v1/admin/apps/app_missing", { token: masterKey }), 404, "unknown app");
  await expectStatus(await api("PUT", `/v1/admin/apps/${appId}/schema`, { token: masterKey, body: { base_revision: 3, schema: { events: {} } } }), 422, "empty schema rejected");
}

let failure = null;
try {
  await main();
} catch (err) {
  failure = err;
} finally {
  if (browser) await browser.close().catch(() => {});
  if (child) {
    child.kill("SIGTERM");
    const exited = await Promise.race([
      new Promise((resolve) => child.once("exit", () => resolve(true))),
      sleep(3000).then(() => false),
    ]);
    if (!exited) child.kill("SIGKILL");
  }
  if (tempDir) await fsp.rm(tempDir, { recursive: true, force: true }).catch(() => {});
  if (failure) {
    console.error(`\n✗ E2E failed after ${checks} passed checks: ${failure.message}`);
    if (serverLog.trim()) console.error(`\n--- dana server log ---\n${serverLog.trim().slice(-4000)}`);
    process.exitCode = 1;
  } else {
    console.log(`\n✓ Atlas Arcade E2E passed: ${checks} checks`);
  }
}
