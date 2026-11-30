import type { Session, Totals } from "./types/api";

export const count = (n: number) => n.toLocaleString("en-US");

export function compact(n: number): string {
  return new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 }).format(n);
}

/** Small amounts keep enough digits to be more than zero. */
export function usd(n: number): string {
  if (n === 0) return "$0.00";
  const digits = n < 0.01 ? 4 : 2;
  return `$${n.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits })}`;
}

export function when(iso: string | undefined): string {
  if (!iso) return "–";
  return new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

export const clock = (iso: string) => new Date(iso).toLocaleTimeString(undefined, { hour12: false });

export function duration(ms: number | undefined): string {
  if (ms === undefined) return "";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const s = ms / 1000;
  if (s < 60) return `${s.toFixed(1)}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${Math.floor(s % 60)}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

export function sessionDuration(s: Session): string {
  if (!s.started_at) return "–";
  return duration(Date.parse(s.ended_at ?? s.last_event_at) - Date.parse(s.started_at));
}

/** The start of a session's own ID: enough to tell sessions apart. */
export const shortId = (id: string) => {
  const own = id.slice(id.indexOf(":") + 1);
  // A version 7 UUID, as Codex uses, begins with the time.
  const timeOrdered = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(own);
  return own.slice(0, timeOrdered ? 13 : 8);
};

export const allTokens = (t: Totals) =>
  t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens;

/** A path inside the project, without the project's own path. */
export const relative = (text: string, root: string | undefined) =>
  root && text.startsWith(`${root}/`) ? text.slice(root.length + 1) : text;

/** A local calendar date as the server writes it. */
export function localDate(d: Date): string {
  const two = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
}
