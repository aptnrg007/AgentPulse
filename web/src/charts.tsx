// Every chart here shows one measure, in one colour, with its values also
// available as a table.
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { noneReported } from "./agents";
import { compact, count, localDate, usd } from "./format";
import type { Group } from "./types/api";

const axis = { fill: "var(--text-secondary)", fontSize: 12 };
const tooltip = {
  contentStyle: { background: "var(--surface-1)", border: "1px solid var(--line)", borderRadius: 6 },
  labelStyle: { color: "var(--text-primary)" },
  itemStyle: { color: "var(--text-primary)" },
  cursor: { fill: "var(--line)", opacity: 0.4 },
};

/** Days without requests are zeros, not gaps in the axis. */
function everyDay(groups: Group[], days: number): { day: string; cost: number; requests: number }[] {
  const byKey = new Map(groups.map((g) => [g.key, g]));
  const first = groups[0]?.key;
  const today = new Date();
  const out = [];
  for (let back = (days || 3650) - 1; back >= 0; back--) {
    const day = localDate(new Date(today.getFullYear(), today.getMonth(), today.getDate() - back));
    // "All time" starts at the first day that has data.
    if (!days && (!first || day < first)) continue;
    const g = byKey.get(day);
    out.push({ day, cost: g?.estimate_usd ?? 0, requests: g?.requests ?? 0 });
  }
  return out;
}

export function DailyCost({ groups, days }: { groups: Group[]; days: number }) {
  const data = everyDay(groups, days);
  return (
    <ResponsiveContainer width="100%" height={240}>
      <BarChart data={data} margin={{ top: 8, right: 8, bottom: 0, left: 8 }}>
        <CartesianGrid vertical={false} stroke="var(--line)" />
        <XAxis dataKey="day" tick={axis} tickLine={false} stroke="var(--line)" minTickGap={24}
          tickFormatter={(d: string) => d.slice(5)} />
        <YAxis tick={axis} tickLine={false} axisLine={false} width={64} tickFormatter={(v: number) => usd(v)} />
        <Tooltip {...tooltip} formatter={(v) => [usd(Number(v)), "estimate, not billing"]} />
        <Bar dataKey="cost" fill="var(--series-1)" radius={[4, 4, 0, 0]} maxBarSize={32} isAnimationActive={false} />
      </BarChart>
    </ResponsiveContainer>
  );
}

export function CostByModel({ groups }: { groups: Group[] }) {
  const data = groups.map((g) => ({ model: g.key || "unknown", cost: g.estimate_usd }));
  return (
    <ResponsiveContainer width="100%" height={Math.max(80, data.length * 36 + 32)}>
      <BarChart data={data} layout="vertical" margin={{ top: 0, right: 16, bottom: 0, left: 8 }}>
        <CartesianGrid horizontal={false} stroke="var(--line)" />
        <XAxis type="number" tick={axis} tickLine={false} axisLine={false} tickFormatter={(v: number) => usd(v)} />
        <YAxis type="category" dataKey="model" tick={axis} tickLine={false} stroke="var(--line)" width={170} />
        <Tooltip {...tooltip} formatter={(v) => [usd(Number(v)), "estimate, not billing"]} />
        <Bar dataKey="cost" fill="var(--series-1)" radius={[0, 4, 4, 0]} maxBarSize={20} isAnimationActive={false} />
      </BarChart>
    </ResponsiveContainer>
  );
}

/** The numbers behind the charts, with both estimates side by side. */
export function UsageTable({ groups, heading, name }: {
  groups: Group[];
  heading: string;
  name?: (g: Group) => React.ReactNode;
}) {
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr>
            <th>{heading}</th><th className="num">Requests</th><th className="num">Input</th>
            <th className="num">Output</th><th className="num">Cache read</th><th className="num">Cache write</th>
            <th className="num">Estimate reported by the agent</th><th className="num">Pricing-table estimate</th>
          </tr>
        </thead>
        <tbody>
          {groups.map((g) => (
            <tr key={g.key}>
              <td>{name ? name(g) : g.key || "unknown"}</td>
              <td className="num">{count(g.requests)}</td>
              <td className="num" title={count(g.input_tokens)}>{compact(g.input_tokens)}</td>
              <td className="num" title={count(g.output_tokens)}>{compact(g.output_tokens)}</td>
              <td className="num" title={count(g.cache_read_tokens)}>{compact(g.cache_read_tokens)}</td>
              <td className="num" title={count(g.cache_write_tokens)}>{compact(g.cache_write_tokens)}</td>
              <td className="num">
                {noneReported(g) ? <span className="muted">not reported</span> : usd(g.reported_estimate_usd)}
              </td>
              <td className="num">
                {usd(g.table_estimate_usd)}
                {g.requests_without_table_price > 0 && (
                  <span className="muted" title={`${g.requests_without_table_price} requests have no table price`}> *</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
