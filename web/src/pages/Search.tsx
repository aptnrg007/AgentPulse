import { useDeferredValue, useState } from "react";
import { useAgents } from "../agents";
import { useApi } from "../api";
import { Async, Card, Empty, Severities } from "../components";
import { relative, shortId, when } from "../format";
import type { Search as Data, Severity } from "../types/api";

const severities: Severity[] = ["critical", "high", "medium", "low", "info"];

const none = { q: "", kind: "", tool: "", severity: "", project: "", days: "", session: "" };

export function Search() {
  const [filter, setFilter] = useState(none);
  const query = useDeferredValue(filter);
  const { selected } = useAgents();
  const params = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== ""));
  if (selected) params.set("provider", selected);
  const value = useApi<Data>(`/api/search?${params}`);
  // The choices stay on screen while results for a new filter load.
  const [known, setKnown] = useState<Data>();
  if (value.state === "ready" && value.data !== known) setKnown(value.data);

  const set = (key: keyof typeof none) => (e: { target: { value: string } }) =>
    setFilter({ ...filter, [key]: e.target.value });
  const select = (key: keyof typeof none, label: string, any: string, options: string[]) => (
    <select value={filter[key]} onChange={set(key)} aria-label={label}>
      <option value="">{any}</option>
      {options.map((o) => <option key={o}>{o}</option>)}
    </select>
  );

  return (
    <Card title="Search events">
      <div className="filters">
        <input type="search" placeholder="Command, path, pattern or evidence" aria-label="Search text"
          value={filter.q} onChange={set("q")} />
        {select("kind", "Kind", "All kinds", known?.kinds ?? [])}
        {select("tool", "Tool", "All tools", known?.options.tools ?? [])}
        {select("severity", "Finding severity", "With or without findings", severities)}
        {select("project", "Project", "All projects", known?.options.projects ?? [])}
        <select value={filter.days} onChange={set("days")} aria-label="Period">
          <option value="">Any time</option>
          <option value="1">Today</option>
          <option value="7">Last 7 days</option>
          <option value="30">Last 30 days</option>
        </select>
        <input type="text" placeholder="Session ID" aria-label="Session" value={filter.session}
          onChange={set("session")} />
        <button type="button" className="action" onClick={() => setFilter(none)}>Clear</button>
      </div>
      <Async value={value}>
        {(d) =>
          d.matches.length === 0 ? (
            <Empty>No events match.</Empty>
          ) : (
            <>
              <div className="scroll">
                <table className="timeline">
                  <thead>
                    <tr>
                      <th>When</th><th>Project</th><th>Session</th><th>Event</th><th>Tool</th>
                      <th>Target</th><th>Findings</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.matches.map(({ event: e, project, severities: found }) => (
                      <tr key={e.id}>
                        <td>{when(e.time)}</td>
                        <td>{project ?? "–"}</td>
                        <td><code>{shortId(e.session_id)}</code></td>
                        <td>
                          <a href={`#/sessions/${encodeURIComponent(e.session_id)}/${e.id}`}>{e.kind}</a>
                        </td>
                        <td>{e.tool?.name}</td>
                        <td className="detail" title={e.tool?.target ?? undefined}>
                          {relative(e.tool?.target ?? "", e.project?.root)}
                        </td>
                        <td><Severities of={found} /></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {d.more && <p className="muted">Only the {d.matches.length} newest are shown. Narrow the search.</p>}
            </>
          )
        }
      </Async>
    </Card>
  );
}
