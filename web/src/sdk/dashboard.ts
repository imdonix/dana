import { useEffect, useState, type DependencyList } from "react";

export type MetricOp =
  | "count"
  | "count_distinct"
  | "sum"
  | "avg"
  | "min"
  | "max"
  | "p50"
  | "p90"
  | "p95"
  | "p99";

export type FilterOp = "eq" | "ne" | "lt" | "lte" | "gt" | "gte" | "in" | "not_in" | "contains";
export type Interval = "minute" | "hour" | "day" | "week" | "month";

export interface RangeInput {
  from?: string | Date;
  to?: string | Date;
  /** Select all stored events regardless of timestamp; do not combine with from/to. */
  all?: boolean;
}

export interface Filter {
  field: string;
  op: FilterOp;
  value: unknown;
}

export interface Metric {
  op: MetricOp;
  field?: string;
  as?: string;
}

export interface FieldDef {
  type: "string" | "number" | "integer" | "boolean" | "timestamp";
  required?: boolean;
  description?: string;
  unit?: string;
  enum?: string[];
  min?: number;
  max?: number;
  min_length?: number;
  max_length?: number;
}

export interface EventDef {
  /** Optional human-readable label for the event type; falls back to the raw event key. */
  display_name?: string;
  description?: string;
  fields: Record<string, FieldDef>;
}

export interface Schema {
  events: Record<string, EventDef>;
}

export interface DanaAppInfo {
  id: string;
  name: string;
}

export interface SchemaResponse {
  revision: number;
  schema: Schema | null;
  app?: DanaAppInfo;
}

export interface QueryMeta {
  from: string;
  to: string;
  scanned: number;
  limit?: number;
  interval?: string;
}

export interface QueryResponse<T = unknown> {
  op: string;
  schema_revision: number;
  meta: QueryMeta;
  data: T;
}

export interface BaseOptions {
  event: string;
  range?: RangeInput;
  filters?: Filter[];
  signal?: AbortSignal;
}

export interface SummaryOptions extends BaseOptions {
  metrics: Metric[];
}

export interface TimeseriesOptions extends BaseOptions {
  metrics: Metric[];
  interval: Interval;
  groupBy?: string[];
  limit?: number;
}

export interface BreakdownOptions extends BaseOptions {
  metrics: Metric[];
  groupBy: string[];
  limit?: number;
}

export interface DistributionOptions extends BaseOptions {
  field: string;
  bins?: number;
}

export interface RowsOptions extends BaseOptions {
  fields?: string[];
  limit?: number;
  offset?: number;
  /** Case-insensitive substring search across device ID, event ID, and all schema field values. */
  search?: string;
}

export interface SummaryResult {
  values: Record<string, number | null>;
  meta: QueryMeta;
  schema_revision: number;
}

export interface GroupedRow {
  bucket?: string;
  group: Record<string, unknown>;
  values: Record<string, number | null>;
}

export interface TimeseriesResult {
  rows: GroupedRow[];
  truncated: boolean;
  meta: QueryMeta;
  schema_revision: number;
}

export interface BreakdownResult {
  rows: GroupedRow[];
  truncated: boolean;
  meta: QueryMeta;
  schema_revision: number;
}

export interface HistogramBucket {
  lower: number;
  upper: number;
  count: number;
}

export interface DistributionStats {
  count: number;
  min: number | null;
  max: number | null;
  avg: number | null;
  p50: number | null;
  p90: number | null;
  p95: number | null;
  p99: number | null;
}

export interface DistributionResult {
  buckets: HistogramBucket[];
  stats: DistributionStats;
  meta: QueryMeta;
  schema_revision: number;
}

export interface EventRow {
  event_id: string;
  device_id: string;
  occurred_at: string;
  data: Record<string, unknown>;
}

export interface RowsResult {
  rows: EventRow[];
  truncated: boolean;
  meta: QueryMeta;
  schema_revision: number;
}

export interface DeleteEventsOptions {
  event: string;
  ids: string[];
  signal?: AbortSignal;
}

export interface DeleteEventsResult {
  event: string;
  requested: number;
  deleted: number;
}

export class DanaError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: unknown;

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message);
    this.name = "DanaError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

export interface DanaClientOptions {
  token?: string;
  baseUrl?: string;
  fetch?: typeof fetch;
}

function tokenFromFragment(): string {
  if (typeof window === "undefined") return "";
  const raw = window.location.hash.replace(/^#/, "");
  if (!raw) return "";
  if (!raw.includes("=")) return raw;
  return new URLSearchParams(raw).get("k") ?? "";
}

function stripSignal(options: BaseOptions): Record<string, unknown> {
  const body: Record<string, unknown> = { event: options.event };
  if (options.range) {
    const range: Record<string, string | boolean> = {};
    if (options.range.all) {
      range.all = true;
    } else {
      if (options.range.from !== undefined) {
        range.from = options.range.from instanceof Date ? options.range.from.toISOString() : options.range.from;
      }
      if (options.range.to !== undefined) {
        range.to = options.range.to instanceof Date ? options.range.to.toISOString() : options.range.to;
      }
    }
    body.range = range;
  }
  if (options.filters && options.filters.length > 0) {
    body.filters = options.filters.map((filter) => ({
      field: filter.field,
      op: filter.op,
      value: filter.value instanceof Date ? filter.value.toISOString() : filter.value,
    }));
  }
  return body;
}

export class DanaClient {
  private token: string;
  private baseUrl: string;
  private readonly fetcher: typeof fetch;

  constructor(options: DanaClientOptions = {}) {
    this.token = options.token ?? tokenFromFragment();
    this.baseUrl = (options.baseUrl ?? "").replace(/\/+$/, "");
    this.fetcher = options.fetch ?? globalThis.fetch.bind(globalThis);
  }

  setToken(token: string): void {
    this.token = token;
  }

  setBaseUrl(baseUrl: string): void {
    this.baseUrl = baseUrl.replace(/\/+$/, "");
  }

  private async request<T>(path: string, init: RequestInit, signal?: AbortSignal): Promise<T> {
    if (!this.token) {
      throw new DanaError(
        0,
        "missing_token",
        "No dashboard read token was found. Open the dashboard using its sharing link; the token is after #k= in the URL.",
      );
    }
    const headers = new Headers(init.headers);
    headers.set("Authorization", `Bearer ${this.token}`);
    if (init.body !== undefined) headers.set("Content-Type", "application/json");

    let response: Response;
    try {
      response = await this.fetcher(this.baseUrl + path, { ...init, headers, signal });
    } catch (err) {
      if (err instanceof DOMException && err.name === "AbortError") throw err;
      if (err instanceof Error && err.name === "AbortError") throw err;
      throw new DanaError(0, "network_error", err instanceof Error ? err.message : "Network request failed");
    }

    const text = await response.text();
    let body: unknown = null;
    if (text) {
      try {
        body = JSON.parse(text);
      } catch {
        body = null;
      }
    }
    if (!response.ok) {
      const apiError = (body as { error?: { code?: string; message?: string; details?: unknown } } | null)?.error;
      throw new DanaError(
        response.status,
        apiError?.code ?? "http_error",
        apiError?.message ?? `Request failed with HTTP ${response.status}`,
        apiError?.details,
      );
    }
    return body as T;
  }

  schema(signal?: AbortSignal): Promise<SchemaResponse> {
    return this.request<SchemaResponse>("/v1/dashboard/schema", { method: "GET" }, signal);
  }

  query<T = unknown>(body: Record<string, unknown>, signal?: AbortSignal): Promise<QueryResponse<T>> {
    return this.request<QueryResponse<T>>("/v1/query", { method: "POST", body: JSON.stringify(body) }, signal);
  }

  async summary(options: SummaryOptions): Promise<SummaryResult> {
    const res = await this.query<{ values: Record<string, number | null> }>(
      { op: "summary", ...stripSignal(options), metrics: options.metrics },
      options.signal,
    );
    return { ...res.data, meta: res.meta, schema_revision: res.schema_revision };
  }

  async timeseries(options: TimeseriesOptions): Promise<TimeseriesResult> {
    const body: Record<string, unknown> = {
      op: "timeseries",
      ...stripSignal(options),
      metrics: options.metrics,
      interval: options.interval,
    };
    if (options.groupBy) body.group_by = options.groupBy;
    if (options.limit !== undefined) body.limit = options.limit;
    const res = await this.query<{ rows: GroupedRow[]; truncated: boolean }>(body, options.signal);
    return { ...res.data, meta: res.meta, schema_revision: res.schema_revision };
  }

  async breakdown(options: BreakdownOptions): Promise<BreakdownResult> {
    const body: Record<string, unknown> = {
      op: "breakdown",
      ...stripSignal(options),
      metrics: options.metrics,
      group_by: options.groupBy,
    };
    if (options.limit !== undefined) body.limit = options.limit;
    const res = await this.query<{ rows: GroupedRow[]; truncated: boolean }>(body, options.signal);
    return { ...res.data, meta: res.meta, schema_revision: res.schema_revision };
  }

  async distribution(options: DistributionOptions): Promise<DistributionResult> {
    const body: Record<string, unknown> = { op: "distribution", ...stripSignal(options), field: options.field };
    if (options.bins !== undefined) body.bins = options.bins;
    const res = await this.query<{ buckets: HistogramBucket[]; stats: DistributionStats }>(body, options.signal);
    return { ...res.data, meta: res.meta, schema_revision: res.schema_revision };
  }

  async rows(options: RowsOptions): Promise<RowsResult> {
    const body: Record<string, unknown> = { op: "rows", ...stripSignal(options) };
    if (options.fields && options.fields.length > 0) body.fields = options.fields;
    if (options.limit !== undefined) body.limit = options.limit;
    if (options.offset !== undefined) body.offset = options.offset;
    if (options.search && options.search.trim() !== "") body.search = options.search.trim();
    const res = await this.query<{ rows: EventRow[]; truncated: boolean }>(body, options.signal);
    return { ...res.data, meta: res.meta, schema_revision: res.schema_revision };
  }

  /** Permanently delete up to 100 records of one event type (dashboard token scope). */
  deleteEvents(options: DeleteEventsOptions): Promise<DeleteEventsResult> {
    return this.request<DeleteEventsResult>(
      "/v1/dashboard/events/delete",
      { method: "POST", body: JSON.stringify({ event: options.event, ids: options.ids }) },
      options.signal,
    );
  }
}

/** Singleton preconfigured from the dashboard URL fragment (#k=<read token>). */
export const dana = new DanaClient();

export interface QueryState<T> {
  data: T | undefined;
  loading: boolean;
  error: Error | null;
  refresh: () => void;
}

/**
 * Runs an async fetcher and re-runs it when deps change or refresh() is called.
 * The fetcher receives an AbortSignal; pass it to dana helpers so stale requests cancel.
 */
export function useDanaQuery<T>(fetcher: (signal: AbortSignal) => Promise<T>, deps: DependencyList): QueryState<T> {
  const [data, setData] = useState<T | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<Error | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    setLoading(true);
    setError(null);
    Promise.resolve()
      .then(() => fetcher(controller.signal))
      .then((result) => {
        if (!active) return;
        setData(result);
        setLoading(false);
      })
      .catch((err: unknown) => {
        if (!active) return;
        const name = err instanceof Error ? err.name : "";
        if (name === "AbortError") return;
        setData(undefined);
        setError(err instanceof Error ? err : new Error(String(err)));
        setLoading(false);
      });
    return () => {
      active = false;
      controller.abort();
    };
    // The caller owns the dependency list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);

  return { data, loading, error, refresh: () => setTick((n) => n + 1) };
}
