// What is known about the coding agents, and the filter that picks one.
import { createContext, useContext } from "react";
import type { AgentSummary, Totals } from "./types/api";

export const Agents = createContext<{ all: AgentSummary[]; selected: string }>({ all: [], selected: "" });

export function useAgents() {
  const { all, selected } = useContext(Agents);
  const find = (id: string) => all.find((a) => a.info.id === id);
  return {
    all,
    selected,
    /** Agents that have recorded something. */
    seen: all.filter((a) => a.activity.sessions > 0 || a.usage.requests > 0),
    name: (id: string) => find(id)?.info.name ?? id,
    /** Whether an agent says if a tool succeeded. Without that, "no errors" means nothing. */
    reportsOutcomes: (id: string) =>
      find(id)?.info.capabilities.find((c) => c.name === "tool_outcomes")?.support !== "no",
  };
}

/** Adds the agent filter to a query. */
export const withAgent = (params: Record<string, string>, agent: string) =>
  new URLSearchParams(agent ? { ...params, provider: agent } : params).toString();

/** What the single estimate figure is made of. It is never billing. */
export function estimateLabel(t: Totals): string {
  if (t.requests_without_reported_estimate === 0) return "Estimate reported by the agent";
  if (t.requests_without_reported_estimate === t.requests) return "Pricing-table estimate";
  return "Estimate: as reported, else from the price table";
}

export const noneReported = (t: Totals) => t.requests > 0 && t.requests_without_reported_estimate === t.requests;
