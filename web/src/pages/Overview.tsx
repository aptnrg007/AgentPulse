import { useApi } from "../api";
import { DailyCost } from "../charts";
import { Async, Card, CoverageNotice, Empty, SessionTable, Tile } from "../components";
import { allTokens, compact, count, usd } from "../format";
import type { Overview as Data } from "../types/api";

export function Overview({ days }: { days: number }) {
  const value = useApi<Data>(`/api/overview?days=${days}`);
  return (
    <Async value={value}>
      {(d) =>
        d.recent.length === 0 ? (
          <Empty>
            Nothing recorded yet. Run <code>agentpulse install claude</code>, then use Claude Code.
          </Empty>
        ) : (
          <>
            <CoverageNotice coverage={d.coverage} />
            <div className="tiles">
              <Tile label="Active sessions" value={count(d.activity.sessions)} />
              <Tile label="Prompts" value={count(d.activity.prompts)} />
              <Tile label="Tool calls" value={count(d.activity.tools)} />
              <Tile label="Errors" value={count(d.activity.errors)} />
              <Tile label="Tokens" value={compact(allTokens(d.usage))} note={`${count(d.usage.requests)} requests`} />
              <Tile label="Estimated cost" value={usd(d.usage.reported_estimate_usd)}
                note="Claude Code-reported estimate, not billing" />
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
