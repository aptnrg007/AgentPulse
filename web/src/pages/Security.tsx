import { useState } from "react";
import { useApi } from "../api";
import { Async, Card, Empty, Tile } from "../components";
import { count, shortId, when } from "../format";
import type { Findings, Severity } from "../types/api";

const severities: Severity[] = ["critical", "high", "medium", "low", "info"];

const categories = {
  secret: "Exposed secret",
  dangerous_command: "Dangerous command",
  sensitive_file: "Sensitive file",
} as const;

export function Security() {
  const [status, setStatus] = useState("open");
  const [severity, setSeverity] = useState("");
  const [category, setCategory] = useState("");
  const value = useApi<Findings>(`/api/findings?${new URLSearchParams({ status })}`);

  return (
    <Async value={value}>
      {(d) => {
        const shown = d.findings.filter(
          (f) => (!severity || f.severity === severity) && (!category || f.category === category),
        );
        return (
          <>
            <div className="tiles">
              {severities.map((s) => (
                <Tile key={s} label={s} value={count(d.findings.filter((f) => f.severity === s).length)} />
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
                        <th>Severity</th><th>What</th><th>Evidence</th><th>When</th><th>Session</th><th>ID</th>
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
                          <td>{when(f.time)}</td>
                          <td><a href={`#/sessions/${encodeURIComponent(f.session_id)}`}><code>{shortId(f.session_id)}</code></a></td>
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
