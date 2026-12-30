import React, {
  useEffect,
  useState,
  type ButtonHTMLAttributes,
  type CSSProperties,
  type HTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
} from "react";

/* -------------------------------------------------------------------------- */
/*  Theme                                                                      */
/* -------------------------------------------------------------------------- */

export type Theme = "light" | "dark";
const THEME_KEY = "dana-theme";
let activeTheme: Theme | null = null;
const themeListeners = new Set<(theme: Theme) => void>();

function preferredTheme(): Theme {
  if (typeof window === "undefined") return "light";
  try {
    const stored = window.localStorage.getItem(THEME_KEY);
    if (stored === "light" || stored === "dark") return stored;
  } catch {
    // Storage can be unavailable in hardened browser contexts.
  }
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

function applyTheme(theme: Theme): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  root.setAttribute("data-theme", theme);
  root.style.colorScheme = theme;
}

function setGlobalTheme(theme: Theme): void {
  activeTheme = theme;
  applyTheme(theme);
  try {
    window.localStorage.setItem(THEME_KEY, theme);
  } catch {
    // Ignore storage failures.
  }
  themeListeners.forEach((listener) => listener(theme));
}

if (typeof document !== "undefined") {
  activeTheme = preferredTheme();
  applyTheme(activeTheme);
  const href = "/vendor/dana-ui.css";
  const hasStylesheet =
    document.querySelector(`link[rel="stylesheet"][href="${href}"]`) !== null ||
    Array.from(document.styleSheets).some((sheet) => sheet.href && sheet.href.endsWith(href));
  if (!hasStylesheet) {
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    link.dataset.danaUi = "true";
    document.head.appendChild(link);
  }
  // Keep theme state in sync between the host shell and dashboard iframe(s) on the same origin.
  window.addEventListener("storage", (event) => {
    if (event.key !== THEME_KEY || (event.newValue !== "light" && event.newValue !== "dark")) return;
    if (event.newValue === activeTheme) return;
    activeTheme = event.newValue;
    applyTheme(activeTheme);
    themeListeners.forEach((listener) => listener(activeTheme as Theme));
  });
}

export interface ThemeController {
  theme: Theme;
  setTheme: (theme: Theme) => void;
  toggle: () => void;
}

/**
 * Shared theme controller. Every useTheme/ThemeToggle instance stays in sync,
 * and Recharts colors can react to the same theme state.
 */
export function useTheme(): ThemeController {
  const [theme, setThemeState] = useState<Theme>(() => activeTheme ?? preferredTheme());
  useEffect(() => {
    themeListeners.add(setThemeState);
    return () => {
      themeListeners.delete(setThemeState);
    };
  }, []);
  return {
    theme,
    setTheme: setGlobalTheme,
    toggle: () => setGlobalTheme((activeTheme ?? preferredTheme()) === "dark" ? "light" : "dark"),
  };
}

/* -------------------------------------------------------------------------- */
/*  Icons (inline SVG, no external assets)                                    */
/* -------------------------------------------------------------------------- */

function Icon({ children, size = 18 }: { children: ReactNode; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {children}
    </svg>
  );
}

const MoonIcon = () => (
  <Icon>
    <path d="M20.5 14.2A8.5 8.5 0 0 1 9.8 3.5a8.5 8.5 0 1 0 10.7 10.7Z" />
  </Icon>
);
const SunIcon = () => (
  <Icon>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.93 4.93l1.42 1.42M17.65 17.65l1.42 1.42M2 12h2M20 12h2M4.93 19.07l1.42-1.42M17.65 6.35l1.42-1.42" />
  </Icon>
);
const ChevronDownIcon = () => (
  <Icon size={16}>
    <path d="m6 9 6 6 6-6" />
  </Icon>
);
const InboxIcon = () => (
  <Icon size={26}>
    <path d="M4 13.5 6.2 5.8A2 2 0 0 1 8.1 4.4h7.8a2 2 0 0 1 1.9 1.4L20 13.5V18a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-4.5Z" />
    <path d="M4 13.5h4l1.2 2h5.6l1.2-2h4" />
  </Icon>
);
const AlertIcon = () => (
  <Icon size={26}>
    <path d="M12 3.5 2.8 19.2a1 1 0 0 0 .9 1.5h16.6a1 1 0 0 0 .9-1.5L12 3.5Z" />
    <path d="M12 9.5v4.5M12 17.2v.1" />
  </Icon>
);
const SearchIcon = () => (
  <Icon size={16}>
    <circle cx="11" cy="11" r="7" />
    <path d="m20 20-3.6-3.6" />
  </Icon>
);
const CloseIcon = () => (
  <Icon size={13}>
    <path d="M6 6l12 12M18 6 6 18" />
  </Icon>
);

export function ThemeToggle({ className }: { className?: string }) {
  const { theme, toggle } = useTheme();
  const label = theme === "dark" ? "Switch to light appearance" : "Switch to dark appearance";
  return (
    <button type="button" className={cx("dana-icon-button dana-glass", className)} onClick={toggle} aria-label={label} title={label}>
      {theme === "dark" ? <SunIcon /> : <MoonIcon />}
    </button>
  );
}

/* -------------------------------------------------------------------------- */
/*  Page shell and layout                                                      */
/* -------------------------------------------------------------------------- */

export function cx(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(" ");
}

export interface PageProps {
  title: string;
  subtitle?: ReactNode;
  eyebrow?: ReactNode;
  brand?: ReactNode;
  actions?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
}

/**
 * Frosted navigation bar, large Apple-style title, and a centered responsive
 * content column. Use it once at the root of a dashboard.
 */
export function Page({ title, subtitle, eyebrow, brand, actions, footer, children, className }: PageProps) {
  return (
    <div className={cx("dana-page", className)}>
      {(brand || actions) && (
        <div className="dana-topbar-wrap">
          <div className="dana-topbar dana-glass">
            <div className="dana-topbar-brand">{brand}</div>
            <div className="dana-topbar-actions">{actions}</div>
          </div>
        </div>
      )}
      <main className="dana-page-inner">
        <header className="dana-hero">
          {eyebrow && <span className="dana-eyebrow">{eyebrow}</span>}
          <h1 className="dana-page-title">{title}</h1>
          {subtitle && <p className="dana-page-subtitle">{subtitle}</p>}
        </header>
        <div className="dana-page-body">{children}</div>
        {footer && <footer className="dana-footer">{footer}</footer>}
      </main>
    </div>
  );
}

export interface GridProps extends HTMLAttributes<HTMLDivElement> {
  columns?: 1 | 2 | 3 | 4;
}

export function Grid({ columns = 2, className, ...rest }: GridProps) {
  return <div className={cx("dana-grid", `dana-grid-${columns}`, className)} {...rest} />;
}

/* -------------------------------------------------------------------------- */
/*  Surfaces                                                                   */
/* -------------------------------------------------------------------------- */

export interface GlassCardProps extends HTMLAttributes<HTMLDivElement> {
  padding?: "none" | "sm" | "md" | "lg";
}

export function GlassCard({ padding = "md", className, ...rest }: GlassCardProps) {
  return <div className={cx("dana-glass dana-card", `dana-pad-${padding}`, className)} {...rest} />;
}

export interface ChartCardProps {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  loading?: boolean;
  error?: Error | string | null;
  onRetry?: () => void;
  empty?: boolean;
  emptyTitle?: string;
  emptyMessage?: string;
  footer?: ReactNode;
  className?: string;
}

/**
 * Glass chart container with built-in loading, empty, error, and retry states.
 * Pass loading/error from useDanaQuery and render any Recharts chart as children.
 */
export function ChartCard({
  title,
  subtitle,
  actions,
  children,
  loading = false,
  error = null,
  onRetry,
  empty = false,
  emptyTitle = "No data yet",
  emptyMessage = "Try a wider time range or a different filter.",
  footer,
  className,
}: ChartCardProps) {
  const errorMessage = error instanceof Error ? error.message : error;
  return (
    <GlassCard className={cx("dana-chart-card", className)} padding="lg">
      <div className="dana-card-header">
        <div>
          <h2 className="dana-card-title">{title}</h2>
          {subtitle && <p className="dana-card-subtitle">{subtitle}</p>}
        </div>
        {actions && <div className="dana-card-actions">{actions}</div>}
      </div>
      <div className="dana-chart-body">
        {loading ? (
          <div className="dana-chart-skeleton" aria-label="Loading chart">
            <Skeleton height={22} width="38%" />
            <Skeleton height={210} radius={18} />
          </div>
        ) : errorMessage ? (
          <ErrorState message={errorMessage} onRetry={onRetry} />
        ) : empty ? (
          <EmptyState title={emptyTitle} message={emptyMessage} />
        ) : (
          children
        )}
      </div>
      {footer && <div className="dana-card-footer">{footer}</div>}
    </GlassCard>
  );
}

/* -------------------------------------------------------------------------- */
/*  Controls                                                                   */
/* -------------------------------------------------------------------------- */

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: "sm" | "md";
  loading?: boolean;
}

export function Button({ variant = "secondary", size = "md", loading = false, className, children, disabled, type = "button", ...rest }: ButtonProps) {
  return (
    <button
      type={type}
      className={cx("dana-button", `dana-button-${variant}`, `dana-button-${size}`, loading && "is-loading", className)}
      disabled={disabled || loading}
      {...rest}
    >
      {loading && <Spinner size={14} />}
      {children}
    </button>
  );
}

export interface SegmentOption<T extends string = string> {
  label: ReactNode;
  value: T;
}

export interface SegmentedControlProps<T extends string = string> {
  options: SegmentOption<T>[];
  value: T;
  onChange: (value: T) => void;
  ariaLabel?: string;
  size?: "sm" | "md";
  className?: string;
}

/** Apple-style pill selector with arrow-key navigation. */
export function SegmentedControl<T extends string = string>({ options, value, onChange, ariaLabel = "View options", size = "md", className }: SegmentedControlProps<T>) {
  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
    event.preventDefault();
    const delta = event.key === "ArrowRight" ? 1 : -1;
    const next = (index + delta + options.length) % options.length;
    onChange(options[next].value);
    const group = event.currentTarget.parentElement;
    const target = group?.children[next] as HTMLElement | undefined;
    target?.focus();
  };

  return (
    <div className={cx("dana-segmented", `dana-segmented-${size}`, className)} role="group" aria-label={ariaLabel}>
      {options.map((option, index) => {
        const active = option.value === value;
        return (
          <button
            key={option.value}
            type="button"
            className={cx("dana-segment", active && "is-active")}
            aria-pressed={active}
            onClick={() => onChange(option.value)}
            onKeyDown={(event) => handleKeyDown(event, index)}
          >
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

export interface SelectOption {
  label: string;
  value: string;
}

export interface SearchFieldProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit?: () => void;
  onClear?: () => void;
  placeholder?: string;
  ariaLabel?: string;
  className?: string;
}

/**
 * Glass pill search field. Pressing Enter submits; the clear button resets via onChange("")
 * and optionally calls onClear. Filtering is performed by the caller (e.g. server-side search).
 */
export function SearchField({
  value,
  onChange,
  onSubmit,
  onClear,
  placeholder = "Search",
  ariaLabel,
  className,
}: SearchFieldProps) {
  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    onSubmit?.();
  };
  const handleClear = () => {
    onChange("");
    onClear?.();
  };
  return (
    <form className={cx("dana-search", className)} role="search" onSubmit={handleSubmit}>
      <span className="dana-search-icon" aria-hidden="true">
        <SearchIcon />
      </span>
      <input
        className="dana-search-input"
        type="search"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        aria-label={ariaLabel ?? placeholder}
        autoComplete="off"
        spellCheck={false}
      />
      {value !== "" && (
        <button type="button" className="dana-search-clear" aria-label="Clear search" onClick={handleClear}>
          <CloseIcon />
        </button>
      )}
    </form>
  );
}


export interface SelectProps {
  options: SelectOption[];
  value: string;
  onChange: (value: string) => void;
  ariaLabel?: string;
  className?: string;
}

/** Glassy native select: reliable on mobile and keyboard accessible. */
export function Select({ options, value, onChange, ariaLabel, className }: SelectProps) {
  return (
    <span className={cx("dana-select", className)}>
      <select aria-label={ariaLabel} value={value} onChange={(event) => onChange(event.target.value)}>
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <span className="dana-select-chevron">
        <ChevronDownIcon />
      </span>
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/*  Metrics and badges                                                         */
/* -------------------------------------------------------------------------- */

export type Tone = "accent" | "green" | "orange" | "red" | "purple" | "teal" | "neutral";

export interface BadgeProps {
  tone?: Tone;
  dot?: boolean;
  children: ReactNode;
  className?: string;
}

export function Badge({ tone = "neutral", dot = false, children, className }: BadgeProps) {
  return (
    <span className={cx("dana-badge", `dana-tone-${tone}`, className)}>
      {dot && <i className="dana-badge-dot" aria-hidden="true" />}
      {children}
    </span>
  );
}

export interface StatCardProps {
  label: ReactNode;
  value?: ReactNode;
  hint?: ReactNode;
  icon?: ReactNode;
  tone?: Tone;
  loading?: boolean;
  className?: string;
}

export function StatCard({ label, value, hint, icon, tone = "accent", loading = false, className }: StatCardProps) {
  return (
    <GlassCard className={cx("dana-stat", className)} padding="md">
      <div className="dana-stat-head">
        <span className="dana-stat-label">{label}</span>
        {icon && <span className={cx("dana-stat-icon", `dana-tone-${tone}`)}>{icon}</span>}
      </div>
      {loading ? (
        <div className="dana-stat-loading">
          <Skeleton height={38} width="58%" radius={12} />
        </div>
      ) : (
        <div className="dana-stat-value">{value ?? "—"}</div>
      )}
      {hint && <div className="dana-stat-hint">{hint}</div>}
    </GlassCard>
  );
}

/* -------------------------------------------------------------------------- */
/*  Tables and states                                                          */
/* -------------------------------------------------------------------------- */

export interface Column<T> {
  key: string;
  label: ReactNode;
  align?: "left" | "right" | "center";
  mono?: boolean;
  render: (row: T) => ReactNode;
}

export interface DataTableProps<T> {
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T, index: number) => string | number;
  title?: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  loading?: boolean;
  error?: Error | string | null;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyMessage?: string;
  maxHeight?: number;
  className?: string;
}

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  title,
  subtitle,
  actions,
  loading = false,
  error = null,
  onRetry,
  emptyTitle = "Nothing here yet",
  emptyMessage = "Rows will appear once events are collected.",
  maxHeight,
  className,
}: DataTableProps<T>) {
  const errorMessage = error instanceof Error ? error.message : error;
  return (
    <GlassCard className={cx("dana-table-card", className)} padding="none">
      {title && (
        <div className="dana-table-title">
          <div>
            <h2 className="dana-card-title">{title}</h2>
            {subtitle && <p className="dana-card-subtitle">{subtitle}</p>}
          </div>
          {actions && <div className="dana-card-actions">{actions}</div>}
        </div>
      )}
      <div className="dana-table-scroll" style={maxHeight ? { maxHeight, overflowY: "auto" } : undefined}>
        <table className="dana-table">
          <thead>
            <tr>
              {columns.map((column) => (
                <th key={column.key} style={{ textAlign: column.align ?? "left" }}>
                  {column.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {loading ? (
              Array.from({ length: 4 }).map((_, rowIndex) => (
                <tr key={`skeleton-${rowIndex}`}>
                  {columns.map((column) => (
                    <td key={column.key} style={{ textAlign: column.align ?? "left" }}>
                      <Skeleton height={14} width={column.key === "index" ? 32 : `${55 + ((rowIndex * 13 + column.key.length * 7) % 35)}%`} />
                    </td>
                  ))}
                </tr>
              ))
            ) : errorMessage ? (
              <tr>
                <td colSpan={columns.length} className="dana-table-empty">
                  <ErrorState message={errorMessage} onRetry={onRetry} />
                </td>
              </tr>
            ) : rows.length === 0 ? (
              <tr>
                <td colSpan={columns.length} className="dana-table-empty">
                  <EmptyState title={emptyTitle} message={emptyMessage} />
                </td>
              </tr>
            ) : (
              rows.map((row, index) => (
                <tr key={rowKey(row, index)}>
                  {columns.map((column) => (
                    <td key={column.key} style={{ textAlign: column.align ?? "left" }} className={column.mono ? "dana-mono" : undefined}>
                      {column.render(row)}
                    </td>
                  ))}
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </GlassCard>
  );
}

export function EmptyState({ title = "No data yet", message, action }: { title?: string; message?: ReactNode; action?: ReactNode }) {
  return (
    <div className="dana-empty">
      <span className="dana-empty-icon">
        <InboxIcon />
      </span>
      <div>
        <div className="dana-empty-title">{title}</div>
        {message && <div className="dana-empty-message">{message}</div>}
      </div>
      {action && <div className="dana-empty-action">{action}</div>}
    </div>
  );
}

export function ErrorState({ title = "Could not load this data", message, onRetry, retryLabel = "Try again" }: { title?: string; message?: ReactNode; onRetry?: () => void; retryLabel?: string }) {
  return (
    <div className="dana-error" role="alert">
      <span className="dana-error-icon">
        <AlertIcon />
      </span>
      <div>
        <div className="dana-error-title">{title}</div>
        {message && <div className="dana-error-message">{message}</div>}
      </div>
      {onRetry && (
        <Button size="sm" onClick={onRetry}>
          {retryLabel}
        </Button>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/*  Loading                                                                    */
/* -------------------------------------------------------------------------- */

export interface SkeletonProps {
  width?: number | string;
  height?: number | string;
  radius?: number | string;
  className?: string;
  style?: CSSProperties;
}

export function Skeleton({ width = "100%", height = 16, radius = 8, className, style }: SkeletonProps) {
  return <span className={cx("dana-skeleton", className)} style={{ width, height, borderRadius: radius, ...style }} aria-hidden="true" />;
}

export function Spinner({ size = 18 }: { size?: number }) {
  return (
    <svg className="dana-spinner" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeOpacity="0.25" strokeWidth="3" />
      <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" strokeWidth="3" strokeLinecap="round" />
    </svg>
  );
}

/* -------------------------------------------------------------------------- */
/*  Formatting helpers                                                         */
/* -------------------------------------------------------------------------- */

export function formatNumber(value: number | null | undefined, options: { maximumFractionDigits?: number; compact?: boolean } = {}): string {
  if (value === null || value === undefined || Number.isNaN(value)) return "—";
  const maximumFractionDigits = options.maximumFractionDigits ?? (Number.isInteger(value) ? 0 : 1);
  return new Intl.NumberFormat("en-US", {
    notation: options.compact ? "compact" : "standard",
    maximumFractionDigits,
  }).format(value);
}

/** Formats a millisecond duration as a short human-readable value (e.g. 2m 14s). */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || Number.isNaN(ms)) return "—";
  const abs = Math.abs(ms);
  if (abs < 1000) return `${formatNumber(ms, { maximumFractionDigits: 0 })} ms`;
  const totalSeconds = ms / 1000;
  if (Math.abs(totalSeconds) < 60) return `${formatNumber(totalSeconds, { maximumFractionDigits: 1 })} s`;
  const sign = totalSeconds < 0 ? "-" : "";
  const seconds = Math.round(Math.abs(totalSeconds));
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const secs = seconds % 60;
  if (hours > 0) return `${sign}${hours}h ${minutes}m`;
  return secs > 0 ? `${sign}${minutes}m ${secs}s` : `${sign}${minutes}m`;
}
