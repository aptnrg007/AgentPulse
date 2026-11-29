import type { ReactNode } from "react";
import { useAgents } from "./agents";
import type { Loaded } from "./api";
import { sessionDuration, shortId, when } from "./format";
import type { Coverage, Session, Severity } from "./types/api";

/** Shows the loading and error states, and the content once there is data. */
export function Async<T>({ value, children }: { value: Loaded<T>; children: (data: T) => ReactNode }) {
  if (value.state === "loading") return <p className="muted" role="status">Loading…</p>;
  if (value.state === "error") return <p className="notice bad" role="alert">⚠ {value.message}</p>;
  return <>{children(value.data)}</>;
}

export const Empty = ({ children }: { children: ReactNode }) => <p className="empty">{children}</p>;

export function Tile({ label, value, note }: { label: string; value: ReactNode; note?: ReactNode }) {
  return (
    <div className="tile">
      <div className="tile-label">{label}</div>
      <div className="tile-value">{value}</div>
      {note && <div className="muted small">{note}</div>}
    </div>
  );
}

export function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="card">
      <h2>{title}</h2>
      {children}
    </section>
  );
}

export function CoverageNotice({ coverage }: { coverage: Coverage }) {
  const { sessions_with_usage: have, sessions_without_usage: lack } = coverage;
  if (lack === 0) return null;
  return (
    <p className="notice warn">
      ⚠ {lack} of {have + lack} sessions in this period {lack === 1 ? "has" : "have"} no usage data, so totals may be too low.
      Claude Code sends usage only while <code>agentpulse serve</code> runs, after <code>agentpulse install</code>.
    </p>
  );
}

const statusMark = { active: "●", ended: "✓", abandoned: "○" } as const;

export const Status = ({ status }: { status: Session["status"] }) => (
  <span className={`status ${status}`}>
    {statusMark[status]} {status}
  </span>
);

export function SessionTable({ sessions }: { sessions: Session[] }) {
  const { name, reportsOutcomes } = useAgents();
  const mixed = new Set(sessions.map((s) => s.provider)).size > 1;
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr>
            <th>Session</th>{mixed && <th>Agent</th>}<th>Project</th><th>Started</th><th>Duration</th><th>Status</th>
            <th className="num">Prompts</th><th className="num">Tools</th><th className="num">Errors</th><th>Model</th>
          </tr>
        </thead>
        <tbody>
          {sessions.map((s) => (
            <tr key={s.id}>
              <td><a href={`#/sessions/${encodeURIComponent(s.id)}`}><code>{shortId(s.id)}</code></a></td>
              {mixed && <td><span className="badge">{name(s.provider)}</span></td>}
              <td title={s.project_root}>{s.project ?? "–"}</td>
              <td>{when(s.started_at)}</td>
              <td>{sessionDuration(s)}</td>
              <td><Status status={s.status} /></td>
              <td className="num">{s.prompts}</td>
              <td className="num">{s.tools}</td>
              <td className="num">
                {reportsOutcomes(s.provider) ? s.errors : <span className="muted" title="not reported">–</span>}
              </td>
              <td>{s.model ?? "–"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export const Severities = ({ of }: { of: Severity[] }) => (
  <>
    {of.map((s, i) => (
      <span key={i} className={`severity ${s}`}>{s} </span>
    ))}
  </>
);
