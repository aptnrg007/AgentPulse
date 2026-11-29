import { useState } from "react";
import { useAgents } from "../agents";
import { useApi } from "../api";
import { Async, Card, Empty, Tile } from "../components";
import { count, shortId, when } from "../format";
import type { Finding, Findings, Severity } from "../types/api";

const severities: Severity[] = ["critical", "high", "medium", "low", "info"];

const categories = {
  secret: "Exposed secret",
  dangerous_command: "Dangerous command",
  sensitive_file: "Sensitive file",
} as const;

function outcomeMeaning(outcome: Finding["outcome"]): string | undefined {
  switch (outcome) {
    case "ran": return "The tool call completed";
    case "blocked": return "The prompt was rejected by your policy: the model did not receive it";
    case "warned": return "The prompt was sent, with a warning";
    case "failed": return "The tool call ran and reported an error";
    case "rejected": return "The tool call was refused: it did not run";
    case "no result": return "No result was recorded: it may have been refused, or still be running";
    default: return undefined;
  }
}

export function Security() {
  const [status, setStatus] = useState("open");
  const [severity, setSeverity] = useState("");
  const [category, setCategory] = useState("");
  const { selected } = useAgents();
  const value = useApi<Findings>(`/api/findings?${new URLSearchParams({ status })}`);

  return (
    <Async value={value}>
      {(d) => {
        // A session's ID begins with its agent's.
        const mine = d.findings.filter((f) => !selected || f.session_id.startsWith(`${selected}:`));
        const shown = mine.filter(
          (f) => (!severity || f.severity === severity) && (!category || f.category === category),
        );
        return (
          <>
            <div className="tiles">
              {severities.map((s) => (
                <Tile key={s} label={s} value={count(mine.filter((f) => f.severity === s).length)} />
              ))}
            </div>
            <Card title="Findings">
              <div className="filters">
                <select value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Status">
                  <option value="open">Open</option>
                  <option value="acknowledged">Acknowledged</option>
                  <option value="dismissed">Dismissed</option>
                  <option value="">Any status</option>
                </select>
                <select value={severity} onChange={(e) => setSeverity(e.target.value)} aria-label="Severity">
                  <option value="">All severities</option>
                  {severities.map((s) => <option key={s}>{s}</option>)}
                </select>
                <select value={category} onChange={(e) => setCategory(e.target.value)} aria-label="Category">
                  <option value="">All categories</option>
                  {Object.entries(categories).map(([k, label]) => <option key={k} value={k}>{label}</option>)}
                </select>
                <span className="muted">{shown.length} of {d.findings.length}{d.more && " (the most severe only)"}</span>
              </div>
              {shown.length === 0 ? (
                <Empty>{d.findings.length ? "No findings match." : `No ${status || "recorded"} findings.`}</Empty>
              ) : (
                <div className="scroll">
                  <table>
                    <thead>
                      <tr>
                        <th>Severity</th><th>What</th><th>Evidence</th><th>Outcome</th><th>When</th><th>Session</th><th>ID</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((f) => (
                        <tr key={f.id}>
                          <td><span className={`severity ${f.severity}`}>{f.severity}</span></td>
                          <td className="wrap">
                            {categories[f.category]} <code className="muted">{f.rule}</code>
                            <div className="muted small">{d.remediations[f.rule]}</div>
                          </td>
                          <td className="wrap">
                            <code>{f.evidence}</code>
                            {f.source === "content" && <div className="muted small">written to a file, not run</div>}
                          </td>
                          <td title={outcomeMeaning(f.outcome)}>{f.outcome ?? "–"}</td>
                          <td>{when(f.time)}</td>
                          <td>
                            <a href={`#/sessions/${encodeURIComponent(f.session_id)}/${f.event_id}`} title="Show in the timeline">
                              <code>{shortId(f.session_id)}</code> →
                            </a>
                          </td>
                          <td><code title={f.status}>{f.id.slice(0, 12)}</code></td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              <p className="muted small">
                Findings are pattern matches: they can be wrong, and their absence proves nothing. Triage with{" "}
                <code>agentpulse security findings ack|dismiss &lt;ID&gt;</code>.
              </p>
            </Card>
          </>
        );
      }}
    </Async>
  );
}
