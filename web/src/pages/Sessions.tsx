import { useDeferredValue, useState } from "react";
import { useAgents, withAgent } from "../agents";
import { useApi } from "../api";
import { Async, Card, Empty, SessionTable } from "../components";
import type { Sessions as Data } from "../types/api";

export function Sessions() {
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [all, setAll] = useState(false);
  const query = useDeferredValue(search);
  const { selected } = useAgents();
  const value = useApi<Data>(`/api/sessions?${withAgent({ q: query, status, ...(all ? { all: "1" } : {}) }, selected)}`);
  return (
    <Card title="Sessions">
      <div className="filters">
        <input type="search" placeholder="Search ID, project, model or directory" aria-label="Search sessions"
          value={search} onChange={(e) => setSearch(e.target.value)} />
        <select value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Status">
          <option value="">Any status</option>
          <option value="active">Active</option>
          <option value="ended">Ended</option>
          <option value="abandoned">Abandoned</option>
        </select>
        <label>
          <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> Show empty sessions
        </label>
      </div>
      <Async value={value}>
        {(d) =>
          d.sessions.length === 0 ? (
            <Empty>{query || status ? "No sessions match." : "No sessions recorded yet."}</Empty>
          ) : (
            <>
              <SessionTable sessions={d.sessions} />
              {d.more && <p className="muted">Only the {d.sessions.length} most recent are shown. Search to narrow.</p>}
            </>
          )
        }
      </Async>
    </Card>
  );
}
