import React, { useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { createRoot } from "react-dom/client";
import { DanaClient, useDanaQuery, type EventDef, type FieldDef } from "../sdk/dashboard";
import {
  Page,
  GlassCard,
  Select,
  SearchField,
  Button,
  Badge,
  ThemeToggle,
  ErrorState,
  EmptyState,
  Skeleton,
  Spinner,
  formatNumber,
  cx,
} from "../ui";
import "./host.css";

const DATA_PAGE_SIZES = [10, 25, 50, 100];
const DATA_PAGE_SIZE = 25;

interface Route {
  dashboardID: string;
  isData: boolean;
  eventType: string | null;
}

interface BrowserEvent {
  name: string;
  label: string;
  hasDisplayName: boolean;
  fields: string[];
  def: EventDef;
}

interface BrowserRow {
  id: string;
  occurred_at: string;
  device_id: string;
  data: Record<string, unknown>;
}

function parseRoute(pathname: string): Route | null {
  // /d/{id}, /d/{id}/data, /d/{id}/data/{eventType}. /frame is served separately.
  const match = /^\/d\/([^/]+)(?:\/data(?:\/([^/]+))?)?\/?$/.exec(pathname);
  if (!match) return null;
  const dashboardID = decodeURIComponent(match[1]);
  const encodedType = match[2];
  return {
    dashboardID,
    isData: pathname.includes(`/d/${match[1]}/data`),
    eventType: encodedType ? decodeURIComponent(encodedType) : null,
  };
}

function tokenFromHash(hash: string): string {
  const raw = hash.replace(/^#/, "");
  if (!raw) return "";
  if (!raw.includes("=")) return raw;
  return new URLSearchParams(raw).get("k") ?? "";
}

function columnLabel(name: string, type: string): ReactNode {
  return (
    <span className="dana-host-col-label">
      <span>{name}</span>
      <small>{type}</small>
    </span>
  );
}

function TrashIcon({ size = 15 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M4 7h16M9.5 7V4.5h5V7M6.5 7l.9 12.2a1.5 1.5 0 0 0 1.5 1.3h6.2a1.5 1.5 0 0 0 1.5-1.3L17.5 7M10 11v5.5M14 11v5.5" />
    </svg>
  );
}

function StatePage({ title, subtitle, eyebrow = "Data browser", children, footer }: { title: string; subtitle: string; eyebrow?: string; children: ReactNode; footer?: ReactNode }) {
  return (
    <Page eyebrow={eyebrow} title={title} subtitle={subtitle} footer={footer}>
      <GlassCard>{children}</GlassCard>
    </Page>
  );
}

type FilterScalar = string | number | boolean;

interface ActiveFilter {
  id: number;
  field: string;
  op: string;
  value: FilterScalar;
  label: string;
}

const OPERATOR_LABELS: Record<string, string> = {
  eq: "is",
  ne: "is not",
  contains: "contains",
  gt: ">",
  gte: "≥",
  lt: "<",
  lte: "≤",
};

function operatorsForField(def: FieldDef | undefined): { value: string; label: string }[] {
  if (!def) return [];
  switch (def.type) {
    case "string":
      if (def.enum && def.enum.length > 0) {
        return [
          { value: "eq", label: "is" },
          { value: "ne", label: "is not" },
        ];
      }
      return [
        { value: "contains", label: "contains" },
        { value: "eq", label: "is" },
        { value: "ne", label: "is not" },
      ];
    case "boolean":
      return [{ value: "eq", label: "is" }];
    case "number":
    case "integer":
    case "timestamp":
      return [
        { value: "eq", label: "is" },
        { value: "ne", label: "is not" },
        { value: "gt", label: ">" },
        { value: "gte", label: "≥" },
        { value: "lt", label: "<" },
        { value: "lte", label: "≤" },
      ];
    default:
      return [{ value: "eq", label: "is" }];
  }
}

function defaultValueForField(def: FieldDef | undefined): string {
  if (!def) return "";
  if (def.type === "boolean") return "true";
  if (def.type === "string" && def.enum && def.enum.length > 0) return def.enum[0];
  return "";
}

function filterInputPlaceholder(def: FieldDef | undefined): string {
  switch (def?.type) {
    case "timestamp":
      return "2026-12-30T12:00:00Z";
    case "integer":
      return "e.g. 90";
    case "number":
      return "e.g. 60.5";
    default:
      return "Type a value…";
  }
}

function compactTimestamp(value: string): string {
  // Stored payload/occurred timestamps are canonical UTC: YYYY-MM-DDTHH:MM:SS.fffffffffZ
  if (value.length >= 19 && value[10] === "T") return `${value.slice(0, 10)} ${value.slice(11, 19)}`;
  return value;
}

function shortEventId(id: string): string {
  return id.length > 12 ? `${id.slice(0, 12)}…` : id;
}

function renderCellValue(value: unknown, type: string): ReactNode {
  if (value === undefined || value === null) return <span className="dana-host-missing">—</span>;
  if (type === "boolean") {
    return <Badge tone={value === true || value === "true" ? "green" : "neutral"}>{String(value)}</Badge>;
  }
  if (type === "timestamp") {
    return (
      <span className="dana-host-cell-mono" title={String(value)}>
        {compactTimestamp(String(value))}
      </span>
    );
  }
  if (type === "number" || type === "integer") {
    return <span className="dana-host-cell-mono">{String(value)}</span>;
  }
  return (
    <span className="dana-host-cell-text" title={String(value)}>
      {String(value)}
    </span>
  );
}

function FilterIcon({ size = 15 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3.5 5h17l-6.5 7.6v5.2l-4 2.2v-7.4L3.5 5Z" />
    </svg>
  );
}

function RefreshIcon({ size = 15 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M20 11a8 8 0 1 0-2.3 6.1M20 4v7h-7" />
    </svg>
  );
}

function ChevronLeftIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="m15 18-6-6 6-6" />
    </svg>
  );
}
function ChevronRightIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="m9 18 6-6-6-6" />
    </svg>
  );
}
function ChevronsLeftIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="m11 17-5-5 5-5M18 17l-5-5 5-5" />
    </svg>
  );
}
function ChevronsRightIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="m6 17 5-5-5-5M13 17l5-5-5-5" />
    </svg>
  );
}

interface DataBrowserViewProps {
  client: DanaClient;
  event: BrowserEvent;
  revision: number;
}

function DataBrowserView({ client, event, revision }: DataBrowserViewProps) {
  const [offset, setOffset] = useState(0);
  const [pageSize, setPageSize] = useState(DATA_PAGE_SIZE);
  const [searchDraft, setSearchDraft] = useState("");
  const [search, setSearch] = useState("");
  const [filters, setFilters] = useState<ActiveFilter[]>([]);
  const [filterOpen, setFilterOpen] = useState(false);
  const [filterField, setFilterField] = useState("");
  const [filterOp, setFilterOp] = useState("eq");
  const [filterValue, setFilterValue] = useState("");
  const [filterError, setFilterError] = useState("");
  const [pendingDelete, setPendingDelete] = useState<BrowserRow | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [filterAnchor, setFilterAnchor] = useState<{ top: number; left: number } | null>(null);
  const filterRef = useRef<HTMLDivElement>(null);

  const eventName = event.name;
  const eventLabel = event.label;
  const fieldNames = event.fields;

  const apiFilters = filters.map(({ field, op, value }) => ({ field, op, value }));
  const filterSignature = JSON.stringify(apiFilters);

  const rowsQ = useDanaQuery(
    (signal) =>
      client.rows({
        event: eventName,
        ...(fieldNames.length > 0 ? { fields: fieldNames } : {}),
        range: { all: true },
        ...(search !== "" ? { search } : {}),
        ...(apiFilters.length > 0 ? { filters: apiFilters } : {}),
        limit: pageSize,
        offset,
        signal,
      }),
    [client, eventName, search, filterSignature, pageSize, offset],
  );

  const total = rowsQ.data?.meta.scanned ?? 0;
  const rowCount = rowsQ.data?.rows?.length ?? 0;
  const page = Math.floor(offset / pageSize) + 1;
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const hasNext = Boolean(rowsQ.data?.truncated);
  const hasPrev = offset > 0;
  const rows: BrowserRow[] = (rowsQ.data?.rows ?? []).map((row) => ({
    id: row.event_id,
    occurred_at: row.occurred_at,
    device_id: row.device_id,
    data: row.data,
  }));

  // If a deletion empties a later page, step back to the previous page.
  useEffect(() => {
    if (!rowsQ.loading && rowsQ.data && rowsQ.data.rows.length === 0 && offset > 0) {
      setOffset(Math.max(0, offset - pageSize));
    }
  }, [rowsQ.loading, rowsQ.data, offset, pageSize]);

  useEffect(() => {
    if (!pendingDelete) return;
    const onKeyDown = (keyboardEvent: KeyboardEvent) => {
      if (keyboardEvent.key === "Escape" && !deleting) {
        setPendingDelete(null);
        setDeleteError(null);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [pendingDelete, deleting]);

  useEffect(() => {
    if (!filterOpen) return;
    const closeFilter = () => {
      setFilterOpen(false);
      setFilterError("");
      setFilterAnchor(null);
    };
    const onPointerDown = (mouseEvent: MouseEvent) => {
      const target = mouseEvent.target as Element | null;
      if (target && filterRef.current && filterRef.current.contains(target)) return;
      if (target && target.closest(".dana-host-th-filter, .dana-host-filter-button")) return;
      closeFilter();
    };
    const onKeyDown = (keyboardEvent: KeyboardEvent) => {
      if (keyboardEvent.key === "Escape") closeFilter();
    };
    const onScroll = (scrollEvent: Event) => {
      const target = scrollEvent.target as Node | null;
      if (target && filterRef.current && filterRef.current.contains(target)) return;
      closeFilter();
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", closeFilter);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", closeFilter);
    };
  }, [filterOpen]);

  const applySearch = () => {
    setSearch(searchDraft.trim());
    setOffset(0);
  };

  const handleSearchChange = (value: string) => {
    setSearchDraft(value);
    if (value === "") {
      setSearch("");
      setOffset(0);
    }
  };

  const clearSearch = () => {
    setSearchDraft("");
    setSearch("");
    setOffset(0);
  };

  const positionFilterPopover = (trigger: HTMLElement, alignRight: boolean) => {
    const rect = trigger.getBoundingClientRect();
    const width = Math.min(372, window.innerWidth - 24);
    const preferredLeft = alignRight ? rect.right - width : rect.left - 8;
    const left = Math.min(Math.max(12, preferredLeft), Math.max(12, window.innerWidth - width - 12));
    const top = Math.max(12, Math.min(rect.bottom + 8, window.innerHeight - 292));
    setFilterAnchor({ top, left });
  };

  const toggleFilterPopover = (mouseEvent: ReactMouseEvent<HTMLButtonElement>) => {
    if (fieldNames.length === 0) return;
    if (filterOpen) {
      setFilterOpen(false);
      setFilterError("");
      setFilterAnchor(null);
      return;
    }
    const nextField = event.def.fields[filterField] ? filterField : fieldNames[0];
    const def = event.def.fields[nextField];
    setFilterField(nextField);
    setFilterOp(operatorsForField(def)[0]?.value ?? "eq");
    setFilterValue(defaultValueForField(def));
    setFilterError("");
    positionFilterPopover(mouseEvent.currentTarget, true);
    setFilterOpen(true);
  };

  const chooseFilterField = (name: string) => {
    const def = event.def.fields[name];
    setFilterField(name);
    setFilterOp(operatorsForField(def)[0]?.value ?? "eq");
    setFilterValue(defaultValueForField(def));
    setFilterError("");
  };

  const openFilterForField = (name: string, trigger: HTMLElement) => {
    const def = event.def.fields[name];
    if (!def) return;
    if (filterOpen && filterField === name) {
      setFilterOpen(false);
      setFilterError("");
      setFilterAnchor(null);
      return;
    }
    setFilterField(name);
    setFilterOp(operatorsForField(def)[0]?.value ?? "eq");
    setFilterValue(defaultValueForField(def));
    setFilterError("");
    positionFilterPopover(trigger, false);
    setFilterOpen(true);
  };

  const applyFilter = () => {
    const def = event.def.fields[filterField];
    if (!def) return;
    const raw = filterValue.trim();
    let value: FilterScalar;
    if (def.type === "boolean") {
      value = raw === "true";
    } else if (def.type === "string") {
      if (raw === "") {
        setFilterError("Enter a value to match.");
        return;
      }
      value = raw;
    } else if (def.type === "number" || def.type === "integer") {
      const parsed = Number(raw);
      if (raw === "" || !Number.isFinite(parsed) || (def.type === "integer" && !Number.isInteger(parsed))) {
        setFilterError(def.type === "integer" ? "Enter a whole number." : "Enter a number.");
        return;
      }
      value = parsed;
    } else if (def.type === "timestamp") {
      const parsed = new Date(raw);
      if (raw === "" || Number.isNaN(parsed.getTime())) {
        setFilterError("Enter an RFC3339 timestamp, for example 2026-12-30T12:00:00Z.");
        return;
      }
      value = parsed.toISOString();
    } else {
      value = raw;
    }
    const opLabel = OPERATOR_LABELS[filterOp] ?? filterOp;
    const displayValue = String(value);
    setFilters((previous) => [
      ...previous,
      {
        id: Date.now() + Math.random(),
        field: filterField,
        op: filterOp,
        value,
        label: `${filterField} ${opLabel} ${displayValue}`,
      },
    ]);
    setFilterOpen(false);
    setFilterError("");
    setFilterAnchor(null);
    setFilterValue(defaultValueForField(def));
    setOffset(0);
  };

  const removeFilter = (id: number) => {
    setFilters((previous) => previous.filter((filter) => filter.id !== id));
    setOffset(0);
  };

  const clearFilters = () => {
    setFilters([]);
    setOffset(0);
  };

  const closeDelete = () => {
    if (deleting) return;
    setPendingDelete(null);
    setDeleteError(null);
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setDeleting(true);
    setDeleteError(null);
    try {
      const result = await client.deleteEvents({ event: eventName, ids: [pendingDelete.id] });
      setPendingDelete(null);
      if (result.deleted !== 0 && rowCount === 1 && offset > 0) {
        setOffset(Math.max(0, offset - pageSize));
      }
      rowsQ.refresh();
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleting(false);
    }
  };

  const hasNarrowing = search !== "" || filters.length > 0;

  let pageInfo: string;
  if (rowsQ.loading && !rowsQ.data) pageInfo = "Loading rows…";
  else if (rowsQ.error) pageInfo = "Rows unavailable";
  else if (total === 0) pageInfo = hasNarrowing ? "No matching records" : "No records";
  else if (rowCount === 0) pageInfo = `No rows on this page · ${formatNumber(total)} ${total === 1 ? "record" : "records"} total`;
  else pageInfo = `Rows ${formatNumber(offset + 1)}–${formatNumber(offset + rowCount)} of ${formatNumber(total)} · page ${page} of ${pages}`;
  const scopeParts: string[] = [];
  if (search !== "") scopeParts.push(`search “${search}”`);
  if (filters.length > 0) scopeParts.push(`${filters.length} ${filters.length === 1 ? "filter" : "filters"}`);
  const summarySubtitle =
    scopeParts.length > 0
      ? `Stored ${eventLabel} records matching ${scopeParts.join(" and ")}.`
      : `All stored ${eventLabel} records, newest first. Search, filter, and manage raw data here.`;
  const emptyTitle = search !== "" && filters.length === 0 ? "No records match this search" : hasNarrowing ? "No records match these filters" : "No records for this event type";
  const emptyMessage =
    search !== "" && filters.length === 0
      ? `No ${eventLabel} records match “${search}”. Try another search term or clear the search.`
      : hasNarrowing
        ? "Try changing or clearing the search and filters to see more rows."
        : "Once the application ingests events of this type, raw records appear here newest-first.";

  const currentFilterDef = event.def.fields[filterField];
  const currentFilterOps = operatorsForField(currentFilterDef);
  const filterValueControl =
    currentFilterDef?.type === "boolean" ? (
      <Select
        ariaLabel="Filter value"
        options={[
          { label: "true", value: "true" },
          { label: "false", value: "false" },
        ]}
        value={filterValue}
        onChange={setFilterValue}
      />
    ) : currentFilterDef?.type === "string" && currentFilterDef.enum && currentFilterDef.enum.length > 0 ? (
      <Select
        ariaLabel="Filter value"
        options={currentFilterDef.enum.map((entry) => ({ label: entry, value: entry }))}
        value={filterValue}
        onChange={setFilterValue}
      />
    ) : (
      <input
        className="dana-host-filter-input"
        aria-label="Filter value"
        value={filterValue}
        onChange={(inputEvent) => {
          setFilterValue(inputEvent.target.value);
          setFilterError("");
        }}
        onKeyDown={(keyboardEvent) => {
          if (keyboardEvent.key === "Enter") {
            keyboardEvent.preventDefault();
            applyFilter();
          }
        }}
        placeholder={filterInputPlaceholder(currentFilterDef)}
        autoComplete="off"
        spellCheck={false}
      />
    );

  return (
    <Page
      eyebrow={
        event.hasDisplayName
          ? `Data browser · ${eventName} · schema revision ${revision}`
          : `Data browser · schema revision ${revision}`
      }
      title={eventLabel}
      subtitle={`Raw ${eventName} records, newest first. Search, filter in the table header toolbar, delete records, and page through every stored event of this type.`}
      footer={
        hasNarrowing
          ? `dana data browser · ${formatNumber(total)} matching ${total === 1 ? "record" : "records"} · ${pageSize} rows per page`
          : `dana data browser · ${formatNumber(total)} ${total === 1 ? "record" : "records"} · ${pageSize} records per page`
      }
    >
      <GlassCard className="dana-host-table dana-host-data-card" padding="none">
        <div className="dana-host-dt-header">
          <div className="dana-host-dt-heading">
            <h2 className="dana-host-dt-title">Records</h2>
            <p className="dana-host-dt-subtitle">{summarySubtitle}</p>
          </div>
          <span className="dana-host-dt-count" aria-live="polite">
            {rowsQ.loading && !rowsQ.data ? <Spinner size={14} /> : null}
            {formatNumber(total)} {total === 1 ? "record" : "records"}
          </span>
        </div>

        <div className="dana-host-toolbar">
          <SearchField
            className="dana-host-search"
            ariaLabel={`Search ${eventLabel} records`}
            placeholder={`Search ${eventLabel} records…`}
            value={searchDraft}
            onChange={handleSearchChange}
            onSubmit={applySearch}
            onClear={clearSearch}
          />
          <div className="dana-host-filter">
            <Button
              variant="secondary"
              size="sm"
              className="dana-host-filter-button"
              onClick={toggleFilterPopover}
              disabled={fieldNames.length === 0}
              aria-haspopup="dialog"
              aria-expanded={filterOpen}
              title={fieldNames.length === 0 ? "This event type has no fields to filter" : "Filter records by a field value"}
            >
              <FilterIcon />
              Filter
              {filters.length > 0 ? <span className="dana-host-filter-count">{filters.length}</span> : null}
            </Button>
          </div>
          <span className="dana-host-toolbar-spacer" />
          <Button variant="ghost" size="sm" className="dana-host-refresh-button" loading={rowsQ.loading} onClick={rowsQ.refresh}>
            <RefreshIcon />
            Refresh
          </Button>
        </div>

        {filters.length > 0 ? (
          <div className="dana-host-filter-chips" aria-label="Active filters">
            {filters.map((filter) => (
              <span key={filter.id} className="dana-host-filter-chip">
                <span className="dana-host-filter-chip-text" title={filter.label}>
                  {filter.label}
                </span>
                <button type="button" className="dana-host-filter-chip-remove" aria-label={`Remove filter ${filter.label}`} title="Remove filter" onClick={() => removeFilter(filter.id)}>
                  ×
                </button>
              </span>
            ))}
            <Button variant="ghost" size="sm" className="dana-host-clear-filters" onClick={clearFilters}>
              Clear filters
            </Button>
          </div>
        ) : null}

        <div className={cx("dana-host-table-scroll", rowsQ.loading && Boolean(rowsQ.data) && "is-refreshing")} aria-busy={rowsQ.loading}>
          <table className="dana-host-dt">
            <thead>
              <tr>
                <th className="dana-host-th dana-host-col-time">{columnLabel("occurred_at", "timestamp")}</th>
                <th className="dana-host-th dana-host-col-device">{columnLabel("device_id", "device")}</th>
                {fieldNames.map((name) => {
                  const type = event.def.fields[name]?.type ?? "string";
                  const numeric = type === "number" || type === "integer";
                  const filtered = filters.some((filter) => filter.field === name);
                  const filterOpenForField = filterOpen && filterField === name;
                  return (
                    <th key={name} className={cx("dana-host-th", "dana-host-col-field", numeric && "is-numeric")}>
                      <span className="dana-host-th-content">
                        {columnLabel(name, type)}
                        <button
                          type="button"
                          className={cx("dana-host-th-filter", (filtered || filterOpenForField) && "is-active")}
                          aria-label={`Filter by ${name}`}
                          aria-haspopup="dialog"
                          aria-expanded={filterOpenForField}
                          title={`Filter by ${name}`}
                          onClick={(mouseEvent) => openFilterForField(name, mouseEvent.currentTarget)}
                        >
                          <FilterIcon size={12} />
                        </button>
                      </span>
                    </th>
                  );
                })}
                <th className="dana-host-th dana-host-col-event">{columnLabel("event_id", "id")}</th>
                <th className="dana-host-th dana-host-col-actions">
                  <span className="dana-host-actions-label">actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rowsQ.loading && !rowsQ.data ? (
                Array.from({ length: 6 }).map((_, skeletonRow) => (
                  <tr key={`skeleton-${skeletonRow}`} className="dana-host-tr">
                    <td className="dana-host-td dana-host-col-time">
                      <Skeleton height={12} width="78%" />
                    </td>
                    <td className="dana-host-td dana-host-col-device">
                      <Skeleton height={12} width="68%" />
                    </td>
                    {fieldNames.map((name, fieldIndex) => {
                      const type = event.def.fields[name]?.type ?? "string";
                      const numeric = type === "number" || type === "integer";
                      return (
                        <td key={name} className={cx("dana-host-td", "dana-host-col-field", numeric && "is-numeric")}>
                          <Skeleton height={12} width={`${42 + ((skeletonRow * 19 + fieldIndex * 11) % 44)}%`} />
                        </td>
                      );
                    })}
                    <td className="dana-host-td dana-host-col-event">
                      <Skeleton height={12} width="72%" />
                    </td>
                    <td className="dana-host-td dana-host-col-actions">
                      <Skeleton height={22} width={22} radius={7} />
                    </td>
                  </tr>
                ))
              ) : rowsQ.error ? (
                <tr>
                  <td className="dana-host-td dana-host-td-state" colSpan={fieldNames.length + 4}>
                    <ErrorState message={rowsQ.error.message} onRetry={rowsQ.refresh} />
                  </td>
                </tr>
              ) : rows.length === 0 ? (
                <tr>
                  <td className="dana-host-td dana-host-td-state" colSpan={fieldNames.length + 4}>
                    <EmptyState title={emptyTitle} message={emptyMessage} />
                  </td>
                </tr>
              ) : (
                rows.map((row) => (
                  <tr key={row.id} className="dana-host-tr">
                    <td className="dana-host-td dana-host-col-time">
                      <span className="dana-host-cell-mono" title={row.occurred_at}>
                        {compactTimestamp(row.occurred_at)}
                      </span>
                    </td>
                    <td className="dana-host-td dana-host-col-device">
                      <span className="dana-host-device-chip" title={row.device_id}>
                        {row.device_id}
                      </span>
                    </td>
                    {fieldNames.map((name) => {
                      const type = event.def.fields[name]?.type ?? "string";
                      const numeric = type === "number" || type === "integer";
                      return (
                        <td key={name} className={cx("dana-host-td", "dana-host-col-field", numeric && "is-numeric")}>
                          {renderCellValue(row.data[name], type)}
                        </td>
                      );
                    })}
                    <td className="dana-host-td dana-host-col-event">
                      <span className="dana-host-cell-mono dana-host-event-id" title={row.id}>
                        {shortEventId(row.id)}
                      </span>
                    </td>
                    <td className="dana-host-td dana-host-col-actions">
                      <button
                        type="button"
                        className="dana-host-row-action dana-host-delete-button"
                        aria-label={`Delete ${row.id}`}
                        title="Delete record"
                        onClick={() => {
                          setDeleteError(null);
                          setPendingDelete(row);
                        }}
                      >
                        <TrashIcon />
                      </button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>

        <div className="dana-host-pagination">
          <span className="dana-host-page-info">{pageInfo}</span>
          <div className="dana-host-dt-footer-controls">
            <label className="dana-host-rows-label">
              <span>Rows per page</span>
              <Select
                className="dana-host-rows-select"
                ariaLabel="Rows per page"
                options={DATA_PAGE_SIZES.map((size) => ({ label: String(size), value: String(size) }))}
                value={String(pageSize)}
                onChange={(value) => {
                  const nextSize = Number(value);
                  if (Number.isFinite(nextSize) && nextSize > 0) {
                    setPageSize(nextSize);
                    setOffset(0);
                  }
                }}
              />
            </label>
            <div className="dana-host-pagination-buttons">
              <button type="button" className="dana-host-page-button" aria-label="First page" title="First page" disabled={!hasPrev || rowsQ.loading} onClick={() => setOffset(0)}>
                <ChevronsLeftIcon />
              </button>
              <button type="button" className="dana-host-page-button" aria-label="Previous" title="Previous page" disabled={!hasPrev || rowsQ.loading} onClick={() => setOffset(Math.max(0, offset - pageSize))}>
                <ChevronLeftIcon />
              </button>
              <button type="button" className="dana-host-page-button" aria-label="Next" title="Next page" disabled={!hasNext || rowsQ.loading} onClick={() => setOffset(offset + pageSize)}>
                <ChevronRightIcon />
              </button>
              <button
                type="button"
                className="dana-host-page-button"
                aria-label="Last page"
                title="Last page"
                disabled={!hasNext || rowsQ.loading}
                onClick={() => setOffset(Math.max(0, (pages - 1) * pageSize))}
              >
                <ChevronsRightIcon />
              </button>
            </div>
          </div>
        </div>
      </GlassCard>

      {pendingDelete && (
        <div
          className="dana-host-modal-backdrop"
          onMouseDown={(mouseEvent) => {
            if (mouseEvent.target === mouseEvent.currentTarget) closeDelete();
          }}
        >
          <div className="dana-glass dana-host-modal" role="dialog" aria-modal="true" aria-labelledby="dana-host-delete-title">
            <div className="dana-host-modal-icon" aria-hidden="true">
              <TrashIcon />
            </div>
            <h2 id="dana-host-delete-title" className="dana-host-modal-title">
              Delete this {eventLabel} record?
            </h2>
            <p className="dana-host-modal-copy">
              This permanently removes event <code>{pendingDelete.id}</code> from dana for this application. Deletion cannot be undone.
            </p>
            {deleteError && (
              <div className="dana-host-modal-error" role="alert">
                {deleteError}
              </div>
            )}
            <div className="dana-host-modal-actions">
              <Button variant="secondary" onClick={closeDelete} disabled={deleting} autoFocus>
                Cancel
              </Button>
              <Button variant="danger" onClick={confirmDelete} loading={deleting}>
                Delete permanently
              </Button>
            </div>
          </div>
        </div>
      )}
      {filterOpen && filterAnchor
        ? createPortal(
            <div
              ref={filterRef}
              className="dana-host-filter-popover"
              role="dialog"
              aria-label="Filter records"
              style={{ top: filterAnchor.top, left: filterAnchor.left }}
            >
              <div className="dana-host-filter-popover-head">
                <span>Filter {eventLabel}</span>
                <button
                  type="button"
                  className="dana-host-popover-close"
                  aria-label="Close filter popover"
                  onClick={() => {
                    setFilterOpen(false);
                    setFilterError("");
                    setFilterAnchor(null);
                  }}
                >
                  ×
                </button>
              </div>
              <div className="dana-host-filter-fields">
                <label className="dana-host-filter-field">
                  <span>Field</span>
                  <Select
                    ariaLabel="Filter field"
                    options={fieldNames.map((name) => ({ label: name, value: name }))}
                    value={filterField}
                    onChange={chooseFilterField}
                  />
                </label>
                <label className="dana-host-filter-field">
                  <span>Operator</span>
                  <Select ariaLabel="Filter operator" options={currentFilterOps} value={filterOp} onChange={setFilterOp} />
                </label>
                <label className="dana-host-filter-field dana-host-filter-field-wide">
                  <span>Value</span>
                  {filterValueControl}
                </label>
              </div>
              {filterError ? (
                <div className="dana-host-filter-error" role="alert">
                  {filterError}
                </div>
              ) : null}
              <div className="dana-host-filter-popover-actions">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setFilterOpen(false);
                    setFilterError("");
                    setFilterAnchor(null);
                  }}
                >
                  Cancel
                </Button>
                <Button variant="primary" size="sm" onClick={applyFilter}>
                  Apply filter
                </Button>
              </div>
            </div>,
            document.body,
          )
        : null}
    </Page>
  );
}

function HostApp() {
  const [pathname, setPathname] = useState(() => window.location.pathname);
  const [hash, setHash] = useState(() => window.location.hash);

  useEffect(() => {
    const syncLocation = () => {
      setPathname(window.location.pathname);
      setHash(window.location.hash);
    };
    window.addEventListener("popstate", syncLocation);
    window.addEventListener("hashchange", syncLocation);
    return () => {
      window.removeEventListener("popstate", syncLocation);
      window.removeEventListener("hashchange", syncLocation);
    };
  }, []);

  const route = useMemo(() => parseRoute(pathname), [pathname]);
  const token = tokenFromHash(hash);
  const client = useMemo(() => new DanaClient({ token }), [token]);
  const schemaQ = useDanaQuery((signal) => client.schema(signal), [client]);

  const appName = schemaQ.data?.app?.name ?? "Dashboard";
  const appInitial = (appName.trim().charAt(0) || "d").toUpperCase();
  const revision = schemaQ.data?.revision ?? 0;

  const events = useMemo<BrowserEvent[]>(() => {
    const schemaEvents = schemaQ.data?.schema?.events;
    if (!schemaEvents) return [];
    return Object.keys(schemaEvents)
      .sort()
      .map((name) => {
        const def = schemaEvents[name];
        const displayName = typeof def.display_name === "string" ? def.display_name.trim() : "";
        return {
          name,
          label: displayName || name,
          hasDisplayName: displayName.length > 0,
          fields: Object.keys(def.fields ?? {}).sort(),
          def,
        };
      });
  }, [schemaQ.data]);

  const navigate = (path: string, replace = false) => {
    const target = path + window.location.hash;
    if (replace) window.history.replaceState(null, "", target);
    else window.history.pushState(null, "", target);
    setPathname(window.location.pathname);
    setHash(window.location.hash);
  };

  const hrefFor = (path: string) => path + (hash || window.location.hash);

  // /d/{id}/data opens the first event type in the active schema.
  useEffect(() => {
    if (route?.isData && !route.eventType && events.length > 0) {
      navigate(`/d/${encodeURIComponent(route.dashboardID)}/data/${encodeURIComponent(events[0].name)}`, true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route, events]);

  useEffect(() => {
    const currentEvent = route?.eventType ? events.find((entry) => entry.name === route.eventType) : undefined;
    const title = route?.isData
      ? `${currentEvent?.label ?? route.eventType ?? "Data browser"} · Data browser · ${appName}`
      : `${appName} · dana dashboard`;
    document.title = title;
  }, [route, appName, events]);

  const handleLinkClick = (event: ReactMouseEvent<HTMLAnchorElement>, path: string) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    navigate(path);
  };

  const dashboardPath = route ? `/d/${encodeURIComponent(route.dashboardID)}` : "/";
  const dashboardHref = hrefFor(dashboardPath);
  const isDataView = !route || route.isData;
  const currentType = route?.eventType ?? null;

  let dataContent: ReactNode;
  if (!route) {
    dataContent = (
      <StatePage eyebrow="Dashboard" title="Page not found" subtitle="This address does not match a dashboard route.">
        <EmptyState title="Unknown dashboard route" message="Use the sharing link from the dashboard publish response." />
      </StatePage>
    );
  } else {
    const dashboardID = route.dashboardID;
    const encodedID = encodeURIComponent(dashboardID);
    const openType = (name: string) => navigate(`/d/${encodedID}/data/${encodeURIComponent(name)}`);
    const currentEvent = currentType ? events.find((entry) => entry.name === currentType) : undefined;

    if (schemaQ.loading && !schemaQ.data) {
      dataContent = (
        <Page eyebrow="Data browser" title="Loading schema…" subtitle="Preparing the built-in data browser for every event type.">
          <GlassCard>
            <div className="dana-host-skeleton-stack">
              <Skeleton height={18} width="32%" />
              <Skeleton height={240} radius={16} />
            </div>
          </GlassCard>
        </Page>
      );
    } else if (schemaQ.error) {
      dataContent = (
        <StatePage
          eyebrow="Data browser"
          title="Data browser"
          subtitle="The built-in data browser needs a valid dashboard token and access to the schema."
        >
          <ErrorState title="Could not load the dashboard schema" message={schemaQ.error.message} onRetry={schemaQ.refresh} />
        </StatePage>
      );
    } else if (!schemaQ.data?.schema || revision === 0) {
      dataContent = (
        <StatePage
          eyebrow="Data browser"
          title="Data browser"
          subtitle="Data browsers appear automatically for every event type once a schema is published."
        >
          <EmptyState
            title="No schema published yet"
            message="Publish a schema with the master key; dana adds a header item and data browser for every event type."
          />
        </StatePage>
      );
    } else if (!currentType) {
      dataContent = (
        <Page eyebrow="Data browser" title="Data browser" subtitle="Opening the first event type…">
          <GlassCard>
            <div className="dana-host-inline-loading">
              <Spinner size={18} />
              <span>Opening the first event type…</span>
            </div>
          </GlassCard>
        </Page>
      );
    } else if (!currentEvent) {
      dataContent = (
        <StatePage
          eyebrow="Data browser"
          title={currentType}
          subtitle="This event type is not part of the active schema."
        >
          <EmptyState
            title="Event type not found"
            message={`“${currentType}” does not exist in schema revision ${revision}.`}
            action={
              events.length > 0 ? (
                <Button variant="primary" size="sm" onClick={() => openType(events[0].name)}>
                  Open {events[0].label}
                </Button>
              ) : undefined
            }
          />
        </StatePage>
      );
    } else {
      dataContent = (
        <DataBrowserView
          key={`${encodedID}:${currentEvent.name}:${revision}:${token ? "tok" : "anon"}`}
          client={client}
          event={currentEvent}
          revision={revision}
        />
      );
    }
  }

  return (
    <div className="dana-host">
      <header className="dana-host-header">
        <div className="dana-glass dana-host-bar">
          <a className="dana-host-brand" href={dashboardHref} onClick={(event) => handleLinkClick(event, dashboardPath)} aria-label={`${appName} dashboard`}>
            <span className="dana-brand-mark dana-host-brand-mark" aria-hidden="true">
              {appInitial}
            </span>
            <span className="dana-host-app-name">{appName}</span>
          </a>

          <nav className="dana-host-nav-scroll" aria-label="Dashboard navigation">
            <div className="dana-host-nav">
              <a
                className={cx("dana-host-nav-link", !isDataView && "is-active")}
                href={dashboardHref}
                aria-current={!isDataView ? "page" : undefined}
                onClick={(event) => handleLinkClick(event, dashboardPath)}
              >
                Dashboard
              </a>
              {route
                ? events.map((entry) => {
                    const path = `/d/${encodeURIComponent(route.dashboardID)}/data/${encodeURIComponent(entry.name)}`;
                    const selected = route.isData && currentType === entry.name;
                    return (
                      <a
                        key={entry.name}
                        className={cx(
                          "dana-host-nav-link",
                          "dana-host-event-link",
                          !entry.hasDisplayName && "is-raw",
                          selected && "is-active",
                        )}
                        href={hrefFor(path)}
                        aria-current={selected ? "page" : undefined}
                        title={`${entry.hasDisplayName ? `${entry.label} (${entry.name})` : entry.name} data browser · ${entry.fields.length} ${entry.fields.length === 1 ? "field" : "fields"}`}
                        onClick={(event) => handleLinkClick(event, path)}
                      >
                        {entry.label}
                      </a>
                    );
                  })
                : null}
            </div>
          </nav>

          <div className="dana-host-bar-end">
            {revision > 0 ? (
              <span className="dana-host-rev" title="Active schema revision">
                schema v{revision}
              </span>
            ) : null}
            <ThemeToggle className="dana-host-theme" />
          </div>
        </div>
      </header>

      <main className={cx("dana-host-main", isDataView ? "is-data" : "is-dashboard")}>
        {isDataView ? (
          dataContent
        ) : (
          <iframe
            className="dana-host-frame"
            title={`${appName} dashboard`}
            src={`/d/${encodeURIComponent(route!.dashboardID)}/frame${hash}`}
          />
        )}
      </main>
    </div>
  );
}

const root = document.getElementById("host-root");
if (root) createRoot(root).render(<HostApp />);
