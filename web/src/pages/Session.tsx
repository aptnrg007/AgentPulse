import { Fragment, useEffect, useRef, useState } from "react";
import { useApi } from "../api";
import { UsageTable } from "../charts";
import { Changes } from "../diff";
import { Async, Card, Empty, Severities, Status, Tile } from "../components";
import { clock, count, duration, sessionDuration, shortId, usd, when } from "../format";
import type { Row, SessionDetail, SessionEvents } from "../types/api";

export function Session({ id, focus }: { id: string; focus: string }) {
  const detail = useApi<SessionDetail>(`/api/sessions/${encodeURIComponent(id)}`);
  const events = useApi<SessionEvents>(`/api/sessions/${encodeURIComponent(id)}/events`);
  return (
    <>
      <Async value={detail}>
        {({ session: s, usage }) => (
          <>
            <h1>Session <code>{shortId(s.id)}</code> <Status status={s.status} /></h1>
            <p className="muted">
              {s.project ?? "no project"}
              {s.project_root && <> · <code>{s.project_root}</code></>} · {s.model ?? "model unknown"} · started{" "}
              {when(s.started_at)}
              {s.end_reason && <> · ended: {s.end_reason}</>}
            </p>
            <div className="tiles">
              <Tile label="Duration" value={sessionDuration(s)} />
              <Tile label="Prompts" value={count(s.prompts)} />
              <Tile label="Tool calls" value={count(s.tools)} />
              <Tile label="Errors" value={count(s.errors)} />
              <Tile label="Estimated cost"
                value={usage.total.requests ? usd(usage.total.reported_estimate_usd) : "–"}
                note={usage.total.requests ? "Claude Code-reported estimate" : "no usage data for this session"} />
            </div>
            {usage.total.requests > 0 && (
              <Card title="Usage by model">
                <UsageTable groups={usage.by_model} heading="Model" />
              </Card>
            )}
          </>
        )}
      </Async>
      <p>
        <a href={`/api/sessions/${encodeURIComponent(id)}/export`} download>Export events (JSON Lines)</a>
      </p>
      <Card title="Changes">
        <Changes key={id} id={id} />
      </Card>
      <Card title="Timeline">
        <Async value={events}>
          {({ rows, findings }) => (
            <Timeline rows={rows} findings={findings} focus={focus}
              root={detail.state === "ready" ? detail.data.session.project_root : undefined} />
          )}
        </Async>
      </Card>
    </>
  );
}

const failed = (r: Row) => r.status?.startsWith("error") === true || r.status === "rejected";

/** A path inside the project, without the project's own path. */
const relative = (text: string, root: string | undefined) =>
  root && text.startsWith(`${root}/`) ? text.slice(root.length + 1) : text;

function Timeline({ rows, root, findings, focus }: {
  rows: Row[];
  root: string | undefined;
  findings: SessionEvents["findings"];
  /** An event to open and scroll to, as when following a finding. */
  focus: string;
}) {
  const [kind, setKind] = useState("");
  const [tool, setTool] = useState("");
  const [search, setSearch] = useState("");
  const [onlyFailed, setOnlyFailed] = useState(false);
  const [severity, setSeverity] = useState("");
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set(focus ? [focus] : []));
  const focused = useRef<HTMLTableRowElement>(null);
  // Once only: later reloads must not pull the reader back.
  useEffect(() => focused.current?.scrollIntoView({ block: "center" }), []);

  if (rows.length === 0) return <Empty>No events recorded.</Empty>;

  const options = (of: (r: Row) => string | undefined) =>
    [...new Set(rows.map(of).filter((v): v is string => !!v))].sort();
  const needle = search.toLowerCase();
  const shown = rows.filter(
    (r) =>
      (!kind || r.event.kind === kind) &&
      (!tool || r.event.tool?.name === tool) &&
      (!onlyFailed || failed(r)) &&
      (!severity || findings[r.event.id]?.some((f) => severity === "any" || f.severity === severity)) &&
      (!needle || (r.detail ?? "").toLowerCase().includes(needle)),
  );
  const toggle = (id: string) => {
    const next = new Set(open);
    if (!next.delete(id)) next.add(id);
    setOpen(next);
  };

  return (
    <>
      <div className="filters">
        <select value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Kind">
          <option value="">All kinds</option>
          {options((r) => r.event.kind).map((k) => <option key={k}>{k}</option>)}
        </select>
        <select value={tool} onChange={(e) => setTool(e.target.value)} aria-label="Tool">
          <option value="">All tools</option>
          {options((r) => r.event.tool?.name).map((t) => <option key={t}>{t}</option>)}
        </select>
        <input type="search" placeholder="Search targets" aria-label="Search targets" value={search}
          onChange={(e) => setSearch(e.target.value)} />
        <select value={severity} onChange={(e) => setSeverity(e.target.value)} aria-label="Findings">
          <option value="">With or without findings</option>
          <option value="any">Any finding</option>
          {["critical", "high", "medium", "low", "info"].map((s) => <option key={s}>{s}</option>)}
        </select>
        <label>
          <input type="checkbox" checked={onlyFailed} onChange={(e) => setOnlyFailed(e.target.checked)} /> Failures only
        </label>
        <span className="muted">{shown.length} of {rows.length}</span>
      </div>
      <div className="scroll">
        <table className="timeline">
          <thead>
            <tr>
              <th>Time</th><th>Event</th><th>Tool</th><th>Detail</th><th>Result</th><th className="num">Took</th>
              <th>Findings</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const e = r.event;
              const expanded = open.has(e.id);
              return (
                <Fragment key={e.id}>
                  <tr ref={e.id === focus ? focused : undefined} className={e.id === focus ? "focused" : undefined}>
                    <td>{clock(e.time)}</td>
                    <td className={r.nested ? "nested" : undefined}>
                      <button type="button" className="expand" aria-expanded={expanded} onClick={() => toggle(e.id)}>
                        {expanded ? "▾" : "▸"} {e.kind}
                      </button>
                      {r.injected && <span className="muted"> (injected)</span>}
                    </td>
                    <td>{e.tool?.name}</td>
                    <td className="detail" title={r.detail}>{relative(r.detail ?? "", root)}</td>
                    <td className={failed(r) ? "bad" : undefined}>{failed(r) && "✕ "}{r.status}</td>
                    <td className="num">{duration(r.duration_ms)}</td>
                    <td><Severities of={findings[e.id]?.map((f) => f.severity) ?? []} /></td>
                  </tr>
                  {expanded && (
                    <tr>
                      <td colSpan={7}>
                        {findings[e.id]?.map((f) => (
                          <p key={f.id} className="notice">
                            <span className={`severity ${f.severity}`}>{f.severity}</span> <code>{f.rule}</code>{" "}
                            <code>{f.evidence}</code>
                            {f.outcome && <span className="muted"> · {f.outcome}</span>}
                          </p>
                        ))}
                        <pre>{JSON.stringify(e, null, 2)}</pre>
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>
    </>
  );
}
