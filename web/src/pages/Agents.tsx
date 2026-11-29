import type { ReactNode } from "react";
import { estimateLabel } from "../agents";
import { useApi } from "../api";
import { Async, Card, Empty } from "../components";
import { compact, count, usd } from "../format";
import type { AgentSummary, AgentsResponse } from "../types/api";

const label = (name: string) => name.replaceAll("_", " ");

const support = (a: AgentSummary, capability: string) =>
  a.info.capabilities.find((c) => c.name === capability);

/** A figure, unless the agent does not report what it counts. */
function reported(a: AgentSummary, capability: string, value: ReactNode) {
  const c = support(a, capability);
  return c?.support === "no" ? <span className="muted" title={c.note}>not reported</span> : value;
}

const rows: [string, (a: AgentSummary) => ReactNode][] = [
  ["Active sessions", (a) => count(a.activity.sessions)],
  ["Prompts", (a) => reported(a, "prompts", count(a.activity.prompts))],
  ["Tool calls", (a) => reported(a, "tool_events", count(a.activity.tools))],
  ["Errors", (a) => reported(a, "tool_outcomes", count(a.activity.errors))],
  ["Findings", (a) => count(a.findings)],
  ["Model requests", (a) => reported(a, "token_usage", count(a.usage.requests))],
  ["Input tokens (not cached)", (a) => reported(a, "token_usage", compact(a.usage.input_tokens))],
  ["Output tokens", (a) => reported(a, "token_usage", compact(a.usage.output_tokens))],
  ["Cache read", (a) => reported(a, "token_usage", compact(a.usage.cache_read_tokens))],
  ["Estimated cost", (a) =>
    a.usage.requests === 0 ? "–" : (
      <>
        {usd(a.usage.estimate_usd)}
        <div className="muted small">{estimateLabel(a.usage)}</div>
        {a.usage.requests_without_estimate > 0 && (
          <div className="muted small">leaves out {count(a.usage.requests_without_estimate)} unpriced requests</div>
        )}
      </>
    )],
];

export function AgentComparison({ days }: { days: number }) {
  const value = useApi<AgentsResponse>(`/api/agents?days=${days}`);
  return (
    <Async value={value}>
      {({ agents }) => {
        if (agents.length === 0) return <Empty>No agents are supported by this build.</Empty>;
        const head = (
          <tr>
            <th></th>
            {agents.map((a) => <th key={a.info.id} className="num">{a.info.name}</th>)}
          </tr>
        );
        return (
          <>
            <Card title="Side by side">
              <div className="scroll">
                <table>
                  <thead>{head}</thead>
                  <tbody>
                    {rows.map(([name, figure]) => (
                      <tr key={name}>
                        <td>{name}</td>
                        {agents.map((a) => <td key={a.info.id} className="num">{figure(a)}</td>)}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p className="muted small">
                Agents report different things, so these figures are not a ranking. Costs are estimates, not billing.
              </p>
            </Card>
            <Card title="What each agent reports">
              <div className="scroll">
                <table>
                  <thead>{head}</thead>
                  <tbody>
                    {(agents[0]?.info.capabilities ?? []).map((c) => (
                      <tr key={c.name}>
                        <td>{label(c.name)}</td>
                        {agents.map((a) => {
                          const own = support(a, c.name);
                          return (
                            <td key={a.info.id} className="num">
                              {own?.support}
                              {own?.note && <div className="muted small">{own.note}</div>}
                            </td>
                          );
                        })}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          </>
        );
      }}
    </Async>
  );
}
