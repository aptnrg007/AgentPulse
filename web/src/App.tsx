import { useEffect, useState } from "react";
import { Agents as AgentContext } from "./agents";
import { Revision, useApi, useLiveRevision } from "./api";
import { AgentComparison } from "./pages/Agents";
import { Overview } from "./pages/Overview";
import { Search } from "./pages/Search";
import { Security } from "./pages/Security";
import { Session } from "./pages/Session";
import { Sessions } from "./pages/Sessions";
import { Settings } from "./pages/Settings";
import { Usage } from "./pages/Usage";
import type { AgentsResponse } from "./types/api";

function useHash(): string {
  const [hash, setHash] = useState(window.location.hash);
  useEffect(() => {
    const changed = () => setHash(window.location.hash);
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  }, []);
  return hash;
}

export function App() {
  const { revision, live } = useLiveRevision();
  // Everything that loads data sits inside, so that it reloads on new events.
  return (
    <Revision.Provider value={revision}>
      <Dashboard live={live} />
    </Revision.Provider>
  );
}

function Dashboard({ live }: { live: boolean }) {
  const parts = useHash().replace(/^#\/?/, "").split("/");
  const page = parts[0] ?? "";
  const sessionId = page === "sessions" && parts[1] ? decodeURIComponent(parts[1]) : "";
  const focus = parts[2] ?? "";
  const [days, setDays] = useState(7);
  const [agent, setAgent] = useState("");
  const agents = useApi<AgentsResponse>("/api/agents?days=0");
  const all = agents.state === "ready" ? agents.data.agents : [];
  const seen = all.filter((a) => a.activity.sessions > 0 || a.usage.requests > 0);

  const link = (name: string, label: string) => (
    <a href={`#/${name}`} aria-current={page === name ? "page" : undefined}>{label}</a>
  );

  return (
    <AgentContext.Provider value={{ all, selected: agent }}>
      <header>
        <strong>AgentPulse</strong>
        <nav>
          {link("", "Overview")}
          {link("sessions", "Sessions")}
          {link("search", "Search")}
          {link("usage", "Usage")}
          {link("agents", "Agents")}
          {link("security", "Security")}
          {link("settings", "Settings")}
        </nav>
        <span className="spacer" />
        {seen.length > 1 && !sessionId && ["", "sessions", "search", "usage", "security"].includes(page) && (
          <select value={agent} onChange={(e) => setAgent(e.target.value)} aria-label="Agent">
            <option value="">All agents</option>
            {seen.map((a) => <option key={a.info.id} value={a.info.id}>{a.info.name}</option>)}
          </select>
        )}
        {(page === "" || page === "usage" || page === "agents") && (
          <select value={days} onChange={(e) => setDays(Number(e.target.value))} aria-label="Period">
            <option value={1}>Today</option>
            <option value={7}>Last 7 days</option>
            <option value={30}>Last 30 days</option>
            <option value={90}>Last 90 days</option>
            <option value={0}>All time</option>
          </select>
        )}
        <span className="muted small">{live ? "● live" : "○ not connected"}</span>
      </header>
      <main>
        {sessionId ? <Session key={`${sessionId}/${focus}`} id={sessionId} focus={focus} />
          : page === "sessions" ? <Sessions />
          : page === "usage" ? <Usage days={days} />
          : page === "agents" ? <AgentComparison days={days} />
          : page === "security" ? <Security />
          : page === "search" ? <Search />
          : page === "settings" ? <Settings />
          : <Overview days={days} />}
      </main>
    </AgentContext.Provider>
  );
}
