import { estimateLabel, useAgents, withAgent } from "../agents";
import { useApi } from "../api";
import { DailyCost } from "../charts";
import { Async, Card, CoverageNotice, Empty, SessionTable, Tile } from "../components";
import { allTokens, compact, count, usd } from "../format";
import type { Overview as Data } from "../types/api";

export function Overview({ days }: { days: number }) {
  const { selected, seen, reportsOutcomes } = useAgents();
  const value = useApi<Data>(`/api/overview?${withAgent({ days: String(days) }, selected)}`);
  // Agents whose failures are unknown are not in the error count.
  const silent = (selected ? seen.filter((a) => a.info.id === selected) : seen)
    .filter((a) => !reportsOutcomes(a.info.id));
  return (
    <Async value={value}>
      {(d) =>
        d.recent.length === 0 ? (
          <Empty>
            Nothing recorded yet. Run <code>agentpulse install</code>, then use your coding agent.
          </Empty>
        ) : (
          <>
            <CoverageNotice coverage={d.coverage} />
            <div className="tiles">
              <Tile label="Active sessions" value={count(d.activity.sessions)} />
              <Tile label="Prompts" value={count(d.activity.prompts)} />
              <Tile label="Tool calls" value={count(d.activity.tools)} />
              <Tile label="Errors"
                value={selected && silent.length > 0 ? "not reported" : count(d.activity.errors)}
                note={!selected && silent.length > 0 ? `not reported by ${silent.map((a) => a.info.name).join(", ")}` : undefined} />
              <Tile label="Tokens" value={compact(allTokens(d.usage))} note={`${count(d.usage.requests)} requests`} />
              <Tile label="Estimated cost" value={d.usage.requests ? usd(d.usage.estimate_usd) : "–"}
                note={d.usage.requests ? `${estimateLabel(d.usage)}, not billing` : "no usage data"} />
            </div>
            {d.usage.requests > 0 && (
              <Card title="Estimated cost per day">
                <DailyCost groups={d.by_day} days={d.days} />
              </Card>
            )}
            {d.top_tools.length > 0 && (
              <Card title="Most used tools">
                <ul className="inline">
                  {d.top_tools.map((t) => (
                    <li key={t.tool}><code>{t.tool}</code> {count(t.count)}</li>
                  ))}
                </ul>
              </Card>
            )}
            <Card title="Recent sessions">
              <SessionTable sessions={d.recent} />
              <p><a href="#/sessions">All sessions →</a></p>
            </Card>
          </>
        )
      }
    </Async>
  );
}
