import { useEffect, useState } from "react";
import { get, type Loaded } from "./api";
import { Async, Empty } from "./components";
import type { Diff, DiffPart } from "./types/api";

/** Runs git only when asked, and not again as events arrive. */
export function Changes({ id }: { id: string }) {
  const [asked, setAsked] = useState(0);
  const [value, setValue] = useState<Loaded<Diff>>({ state: "loading" });

  useEffect(() => {
    if (asked === 0) return;
    const abort = new AbortController();
    setValue({ state: "loading" });
    get<Diff>(`/api/sessions/${encodeURIComponent(id)}/diff`, abort.signal).then(
      (data) => setValue({ state: "ready", data }),
      (error: unknown) => {
        if (!abort.signal.aborted) setValue({ state: "error", message: String(error) });
      },
    );
    return () => abort.abort();
  }, [id, asked]);

  return (
    <>
      <button type="button" className="action" onClick={() => setAsked((n) => n + 1)}>
        {asked ? "Compare again" : "Show diff"}
      </button>
      {asked > 0 && <Async value={value}>{(d) => <Result diff={d} />}</Async>}
    </>
  );
}

function Result({ diff: d }: { diff: Diff }) {
  const short = (id?: string) => id?.slice(0, 10) ?? "?";
  return (
    <>
      {d.reason && <p className="notice warn">⚠ {d.reason}</p>}
      {d.root && <p className="muted small"><code>{d.root}</code> · started at {short(d.start)} · last turn at {short(d.end)}</p>}
      {d.omitted.length > 0 && (
        <p className="notice">Not shown, as sensitive: {d.omitted.join(", ")}</p>
      )}
      {d.start && (
        <>
          <h3>Committed during the session</h3>
          {d.committed ? <Patch part={d.committed} /> : <Empty>No new commits were recorded.</Empty>}
          <h3>Uncommitted now</h3>
          <p className="muted small">The current state of the working tree, which may include edits made after the session.</p>
          {d.working_reason && <p className="notice warn">⚠ {d.working_reason}</p>}
          {d.working && (d.working.text ? <Patch part={d.working} /> : <Empty>No uncommitted changes to tracked files.</Empty>)}
          {d.untracked.length > 0 && (
            <p>Untracked files (contents not shown): {d.untracked.map((f) => <code key={f}> {f}</code>)}</p>
          )}
        </>
      )}
    </>
  );
}

function lineClass(line: string): string | undefined {
  if (line.startsWith("diff --git")) return "file";
  if (line.startsWith("@@")) return "hunk";
  if (line.startsWith("+") && !line.startsWith("+++")) return "add";
  if (line.startsWith("-") && !line.startsWith("---")) return "del";
  return undefined;
}

/** Long diffs are drawn only up to a point, so that the page stays usable. */
const maxLines = 3000;

function Patch({ part }: { part: DiffPart }) {
  const lines = part.text.split("\n");
  if (!part.text) return <Empty>Nothing to show.</Empty>;
  return (
    <>
      <div className="diff">
        {lines.slice(0, maxLines).map((line, i) => (
          <div key={i} className={lineClass(line)}>{line || " "}</div>
        ))}
      </div>
      {(part.truncated || lines.length > maxLines) && <p className="muted">The diff is too long to show in full.</p>}
    </>
  );
}
