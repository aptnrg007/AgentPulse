import { noneReported, useAgents, withAgent } from "../agents";
import { useApi } from "../api";
import { CostByModel, DailyCost, UsageTable } from "../charts";
import { Async, Card, CoverageNotice, Empty, Tile } from "../components";
import { compact, count, shortId, usd } from "../format";
import type { Usage as Data } from "../types/api";

export function Usage({ days }: { days: number }) {
  const { selected, name } = useAgents();
  const value = useApi<Data>(`/api/usage?${withAgent({ days: String(days) }, selected)}`);
  return (
    <Async value={value}>
      {(d) => {
        const t = d.report.total;
        const sources = [...new Set(Object.values(d.prices).map((p) => `${p.source_url} (${p.effective_date})`))];
        return (
          <>
            {d.price_warning && <p className="notice warn">⚠ Your pricing.json was ignored: {d.price_warning}</p>}
            <CoverageNotice coverage={d.coverage} />
            {t.requests === 0 ? (
              <Empty>
                No usage in this period. Run <code>agentpulse install</code> and start a new session. Claude Code
                also needs <code>agentpulse serve</code> to be running.
              </Empty>
            ) : (
              <>
                <div className="tiles">
                  <Tile label="Estimate reported by the agent"
                    value={noneReported(t) ? "not reported" : usd(t.reported_estimate_usd)}
                    note={t.requests_without_reported_estimate && !noneReported(t)
                      ? `${count(t.requests_without_reported_estimate)} requests have none`
                      : undefined} />
                  <Tile label="Pricing-table estimate" value={usd(t.table_estimate_usd)}
                    note={t.requests_without_table_price
                      ? `leaves out ${count(t.requests_without_table_price)} requests with no price`
                      : "every request priced"} />
                  <Tile label="Input tokens" value={compact(t.input_tokens)} />
                  <Tile label="Output tokens" value={compact(t.output_tokens)} />
                  <Tile label="Cache read" value={compact(t.cache_read_tokens)} />
                  <Tile label="Cache write" value={compact(t.cache_write_tokens)} />
                </div>
                <p className="muted small">Both figures are estimates, not billing.</p>
                <Card title="Estimated cost per day">
                  <DailyCost groups={d.report.by_day} days={d.days} />
                  <details>
                    <summary>As a table, by day and week</summary>
                    <UsageTable groups={d.report.by_day} heading="Day" />
                    <UsageTable groups={d.report.by_week} heading="Week of" />
                  </details>
                </Card>
                {d.report.by_provider.length > 1 && (
                  <Card title="By agent">
                    <UsageTable groups={d.report.by_provider} heading="Agent" name={(g) => name(g.key)} />
                  </Card>
                )}
                <Card title="Estimated cost by model">
                  <CostByModel groups={d.report.by_model} />
                  <UsageTable groups={d.report.by_model} heading="Model"
                    name={(g) => (
                      <>
                        {g.key || "unknown"}
                        {d.report.by_provider.length > 1 && g.provider && (
                          <span className="badge">{name(g.provider)}</span>
                        )}
                      </>
                    )} />
                </Card>
                <Card title="By project">
                  <UsageTable groups={d.report.by_project} heading="Project" name={(g) => g.label ?? "no project"} />
                </Card>
                <Card title="By session">
                  <UsageTable groups={d.report.by_session.slice(0, 20)} heading="Session"
                    name={(g) => (
                      <a href={`#/sessions/${encodeURIComponent(g.key)}`}>
                        <code>{shortId(g.key)}</code> {g.label}
                      </a>
                    )} />
                  {d.report.by_session.length > 20 && <p className="muted">The 20 costliest are shown.</p>}
                </Card>
                <p className="muted small">Table prices: {sources.join("; ")}. Tool surcharges are not included.</p>
              </>
            )}
          </>
        );
      }}
    </Async>
  );
}
