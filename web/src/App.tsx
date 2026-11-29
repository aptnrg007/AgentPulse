import { useEffect, useState } from "react";
import { Revision, useLiveRevision } from "./api";
import { Overview } from "./pages/Overview";
import { Search } from "./pages/Search";
import { Security } from "./pages/Security";
import { Session } from "./pages/Session";
import { Sessions } from "./pages/Sessions";
import { Settings } from "./pages/Settings";
import { Usage } from "./pages/Usage";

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
  const parts = useHash().replace(/^#\/?/, "").split("/");
  const page = parts[0] ?? "";
  const sessionId = page === "sessions" && parts[1] ? decodeURIComponent(parts[1]) : "";
  const focus = parts[2] ?? "";
  const [days, setDays] = useState(7);
  const { revision, live } = useLiveRevision();

  const link = (name: string, label: string) => (
    <a href={`#/${name}`} aria-current={page === name ? "page" : undefined}>{label}</a>
  );

  return (
    <Revision.Provider value={revision}>
      <header>
        <strong>AgentPulse</strong>
        <nav>
          {link("", "Overview")}
          {link("sessions", "Sessions")}
          {link("search", "Search")}
          {link("usage", "Usage")}
          {link("security", "Security")}
          {link("settings", "Settings")}
        </nav>
        <span className="spacer" />
        {(page === "" || page === "usage") && (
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
          : page === "security" ? <Security />
          : page === "search" ? <Search />
          : page === "settings" ? <Settings />
          : <Overview days={days} />}
      </main>
    </Revision.Provider>
  );
}
