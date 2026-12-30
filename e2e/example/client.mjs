// Atlas Arcade example application client + deterministic demo data generator.
//
// Imported by ../run.mjs (the E2E test) and usable by anyone who wants a sample
// game-like analytics client. Every generated event is valid against
// schema.json; edge events sit exactly on schema constraint boundaries.

const PLATFORMS = ["windows", "macos", "linux", "web", "ios", "android"];
const FPS_BASE = { windows: 84, macos: 72, linux: 78, web: 64, ios: 56, android: 52 };
const PRODUCT_IDS = ["bundle-1", "bundle-2", "bundle-3", "bundle-4", "bundle-5", "bundle-6"];
const PRICES = [499, 999, 1499, 1999, 2999, 4999, 9999];
const ERROR_CODES = ["E_GPU", "E_NETWORK", "E_SAVE", "E_AUDIO"];
const ERROR_MESSAGES = {
  E_GPU: "Frame graph reset after device loss",
  E_NETWORK: "Gateway timed out while syncing save state",
  E_SAVE: "Local save checksum mismatch",
  E_AUDIO: "Audio decoder returned an invalid buffer",
};

function mulberry32(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function pad2(n) {
  return String(n).padStart(2, "0");
}

function minutesAgo(now, minutes) {
  return new Date(now.getTime() - minutes * 60_000);
}

function daysAgo(now, days, hours, minutes) {
  return new Date(now.getTime() - days * 86_400_000 - hours * 3_600_000 - minutes * 60_000);
}

/** Format a Date as RFC3339 with a fixed numeric offset instead of Z. */
function offsetIso(date, offsetHours) {
  const shifted = new Date(date.getTime() + offsetHours * 3_600_000);
  const base = shifted.toISOString().slice(0, 19);
  const sign = offsetHours >= 0 ? "+" : "-";
  const abs = Math.abs(offsetHours);
  return `${base}${sign}${pad2(Math.trunc(abs))}:${pad2(Math.round((abs % 1) * 60))}`;
}

function event(id, type, deviceId, occurredAt, data) {
  return {
    id,
    type,
    device_id: deviceId,
    occurred_at: occurredAt.toISOString(),
    data,
  };
}

/**
 * Build the full Atlas Arcade dataset relative to `nowInput`. The result uses:
 * every event type, every field type, every constraint kind, required and
 * optional fields, omitted optional fields, and boundary-valued edge events.
 */
export function buildDemoEvents(nowInput = new Date()) {
  const now = new Date(Math.floor(nowInput.getTime() / 1000) * 1000);
  const rng = mulberry32(0x0dada);
  const devices = Array.from({ length: 12 }, (_, i) => `device-${pad2(i + 1)}`);
  const events = [];

  // 1. fps_sample: six platforms, samples inside 24h, 1–7d, and 8–14d windows.
  PLATFORMS.forEach((platform, platformIndex) => {
    const total = ["windows", "macos", "linux"].includes(platform) ? 26 : 12;
    const times = [];
    for (let i = 0; i < 4; i++) {
      times.push(minutesAgo(now, 30 + i * 125 + platformIndex * 7));
    }
    for (let i = 0; i < total - 4; i++) {
      const days = 1 + (i % 13);
      const hours = (i * 5 + platformIndex * 2) % 24;
      const mins = ((i * 13 + platformIndex) % 50) + 2;
      times.push(daysAgo(now, days, hours, mins));
    }
    times.forEach((at, i) => {
      let fps = FPS_BASE[platform] + (rng() - 0.5) * 22;
      if (i % 7 === 0) fps -= 16;
      fps = Math.round(Math.max(18, Math.min(240, fps)) * 10) / 10;
      const data = { fps, platform };
      if (i % 3 !== 0) data.level = `level-${(i % 5) + 1}`;
      if (platform !== "web" && i % 2 === 0) data.gpu_tier = ["low", "mid", "high"][(i + platformIndex) % 3];
      if (i % 6 === 0) data.frame_drop = true;
      else if (i % 6 === 3) data.frame_drop = false;
      events.push(event(`fps.${platform}.${i}`, "fps_sample", devices[(i + platformIndex * 2) % devices.length], at, data));
    });
  });

  // 2. session_complete: 26 sessions, including optional region/premium omissions and timestamp offsets.
  const durations = [120000, 480000, 900000, 1800000, 300000, 600000, 240000, 3600000, 720000, 1800000, 540000, 1500000];
  for (let i = 0; i < 26; i++) {
    let at;
    if (i < 3) at = minutesAgo(now, 25 + i * 180);
    else at = daysAgo(now, 1 + ((i - 3) % 12), (i * 3) % 24, (i * 11) % 60);
    const duration = durations[i % durations.length];
    const started = new Date(at.getTime() - duration);
    const data = {
      session_id: `sess-${String(i).padStart(3, "0")}`,
      duration_ms: duration,
      completed: i % 5 !== 0,
      started_at: i % 3 === 0 ? offsetIso(started, 2) : started.toISOString(),
    };
    if (i % 7 !== 5) data.region = ["eu", "us", "apac"][i % 3];
    if (i % 4 === 0) data.is_premium = true;
    else if (i % 4 === 1) data.is_premium = false;
    events.push(event(`session.${i}`, "session_complete", devices[i % devices.length], at, data));
  }

  // 3. purchase: 22 purchases across USD/EUR/JPY with optional discount_pct.
  for (let i = 0; i < 22; i++) {
    const at = i < 2 ? minutesAgo(now, 45 + i * 420) : daysAgo(now, 1 + ((i - 2) % 12), (i * 5 + 3) % 24, (i * 17) % 60);
    const data = {
      product_id: PRODUCT_IDS[i % PRODUCT_IDS.length],
      price_cents: PRICES[i % PRICES.length],
      currency: i % 5 === 0 ? "EUR" : i % 7 === 3 ? "JPY" : "USD",
    };
    if (i % 3 !== 0) data.discount_pct = [0, 10, 25, 50, 100][i % 5];
    events.push(event(`purchase.${i}`, "purchase", devices[(i + 3) % devices.length], at, data));
  }

  // 4. error_report: 18 reports, fatal flags, timezone offsets, optional resolved_at.
  for (let i = 0; i < 18; i++) {
    const at = i < 3 ? minutesAgo(now, 15 + i * 165) : daysAgo(now, 1 + ((i - 3) % 9), (i * 7 + 2) % 24, (i * 23) % 60);
    const code = ERROR_CODES[i % ERROR_CODES.length];
    const data = {
      error_code: code,
      message: ERROR_MESSAGES[code],
      fatal: i % 4 === 0,
      reported_at: i % 3 === 0 ? offsetIso(at, 2) : at.toISOString(),
    };
    if (i % 3 === 0 && at.getTime() + 5 * 60_000 <= now.getTime() - 60_000) {
      data.resolved_at = new Date(at.getTime() + 5 * 60_000).toISOString();
    }
    events.push(event(`error.${i}`, "error_report", devices[(i + 5) % devices.length], at, data));
  }

  // 5. health_ping: payload-free event with data {}.
  for (let i = 0; i < 10; i++) {
    const at = i < 2 ? minutesAgo(now, 8 + i * 300) : daysAgo(now, 1 + ((i - 2) % 8), (i * 4 + 1) % 24, (i * 7) % 60);
    events.push(event(`ping.${i}`, "health_ping", devices[(i + 7) % devices.length], at, {}));
  }

  // 6. Valid boundary events for every constraint kind.
  const eightDaysAgo = daysAgo(now, 8, 4, 20);
  const nineDaysAgo = daysAgo(now, 9, 3, 10);
  const fiveHoursAgo = minutesAgo(now, 300);
  const sixHoursAgo = minutesAgo(now, 360);
  const sevenHoursAgo = minutesAgo(now, 420);
  const eightHoursAgo = minutesAgo(now, 480);
  const nineHoursAgo = minutesAgo(now, 540);
  const tenHoursAgo = minutesAgo(now, 600);
  const threeDaysAgo = daysAgo(now, 3, 0, 0);

  events.push(
    // fps min 0 + level exactly 64 chars; outside the default 7d window but inside 30d.
    // No gpu_tier, so it survives the breaking change.
    event("edge.fps.min", "fps_sample", "device-edge-1", nineDaysAgo, {
      fps: 0,
      platform: "web",
      level: "L".repeat(64),
    }),
    // fps max 600 + gpu_tier high; boundary max, outside 7d, purged by the breaking change.
    event("edge.fps.max", "fps_sample", "device-edge-2", eightDaysAgo, {
      fps: 600,
      platform: "linux",
      gpu_tier: "high",
    }),
    // session_id min 3, duration_ms min 0, completed false, offset timestamp, omitted optional fields.
    event("edge.session.min", "session_complete", "device-edge-3", fiveHoursAgo, {
      session_id: "abc",
      duration_ms: 0,
      completed: false,
      started_at: offsetIso(fiveHoursAgo, -5),
    }),
    // session_id max 40, duration_ms max 86,400,000, region apac, premium true.
    event("edge.session.max", "session_complete", "device-edge-4", threeDaysAgo, {
      session_id: "s".repeat(40),
      duration_ms: 86400000,
      completed: true,
      started_at: offsetIso(new Date(threeDaysAgo.getTime() - 86400000), 5),
      region: "apac",
      is_premium: true,
    }),
    // product_id max 64, price_cents min 0, discount_pct min 0, USD (counts as a zero-value order).
    event("edge.purchase.zero", "purchase", "device-edge-5", sixHoursAgo, {
      product_id: "p".repeat(64),
      price_cents: 0,
      currency: "USD",
      discount_pct: 0,
    }),
    // price_cents max 1,000,000, discount_pct max 100, JPY (not part of the USD revenue stat).
    event("edge.purchase.max", "purchase", "device-edge-6", sevenHoursAgo, {
      product_id: "atlas-deluxe-edition",
      price_cents: 1000000,
      currency: "JPY",
      discount_pct: 100,
    }),
    // EUR purchase with omitted discount_pct.
    event("edge.purchase.eur", "purchase", "device-edge-7", eightHoursAgo, {
      product_id: "atlas-starter-pack",
      price_cents: 2500,
      currency: "EUR",
    }),
    // error message min 1, fatal true, optional resolved_at omitted.
    event("edge.error.min", "error_report", "device-edge-8", nineHoursAgo, {
      error_code: "E_AUDIO",
      message: "x",
      fatal: true,
      reported_at: nineHoursAgo.toISOString(),
    }),
    // error message max 200, fatal false, timestamp offsets.
    event("edge.error.max", "error_report", "device-edge-9", tenHoursAgo, {
      error_code: "E_SAVE",
      message: "e".repeat(200),
      fatal: false,
      reported_at: offsetIso(tenHoursAgo, -5),
      resolved_at: new Date(tenHoursAgo.getTime() + 5 * 60_000).toISOString(),
    }),
  );

  return events;
}

/** Small client wrapper around dana's public ingestion API. */
export class AtlasArcadeClient {
  constructor({ baseUrl, publicKey, batchSize = 50, fetchImpl = globalThis.fetch }) {
    this.baseUrl = baseUrl.replace(/\/+$/, "");
    this.publicKey = publicKey;
    this.batchSize = batchSize;
    this.fetchImpl = fetchImpl;
  }

  headers() {
    return {
      Authorization: `Bearer ${this.publicKey}`,
      "Content-Type": "application/json",
    };
  }

  async ingest(events) {
    const batches = [];
    for (let start = 0; start < events.length; start += this.batchSize) {
      batches.push(events.slice(start, start + this.batchSize));
    }
    const results = [];
    let accepted = 0;
    let rejected = 0;
    let schemaRevision = null;

    for (const batch of batches) {
      const response = await this.fetchImpl(`${this.baseUrl}/v1/ingest`, {
        method: "POST",
        headers: this.headers(),
        body: JSON.stringify({ events: batch }),
      });
      const body = await response.json();
      if (!response.ok) {
        const error = new Error(body?.error?.message ?? `ingest failed with HTTP ${response.status}`);
        error.status = response.status;
        error.code = body?.error?.code;
        error.details = body?.error?.details;
        throw error;
      }
      schemaRevision = body.schema_revision;
      accepted += body.accepted;
      rejected += body.rejected;
      for (const result of body.results) {
        results.push({ ...result, clientId: batch[result.index]?.id ?? null });
      }
    }
    return { accepted, rejected, schemaRevision, results };
  }

  async ingestOne(event) {
    const response = await this.ingest([event]);
    return response.results[0];
  }

  /** Fetches the active schema; returns status 304 with the cached schema when ETag matches. */
  async schema(ifNoneMatch = "") {
    const headers = { Authorization: `Bearer ${this.publicKey}` };
    if (ifNoneMatch) headers["If-None-Match"] = ifNoneMatch;
    const response = await this.fetchImpl(`${this.baseUrl}/v1/schema`, { headers });
    const body = response.status === 304 ? null : await response.json();
    return { status: response.status, etag: response.headers.get("etag"), revision: response.headers.get("x-dana-schema-revision"), body };
  }
}
