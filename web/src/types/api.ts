// Mirrors the JSON of internal/server/api.go. A Go test checks that every key
// the server can send is named here.

export interface Session {
  id: string;
  provider: string;
  project?: string;
  project_root?: string;
  started_at?: string;
  ended_at?: string;
  last_event_at: string;
  end_reason?: string;
  status: "active" | "ended" | "abandoned";
  model?: string;
  model_vendor?: string;
  cwd?: string;
  transcript_path?: string;
  git_root?: string;
  git_head_start?: string;
  git_head_end?: string;
  prompts: number;
  tools: number;
  errors: number;
}

export interface Envelope {
  spec: string;
  id: string;
  time: string;
  provider: { name: string; version: string | null };
  session_id: string;
  project: { id: string; root: string } | null;
  kind: string;
  event_name?: string;
  model?: { vendor?: string; name: string };
  usage?: {
    input?: number;
    output?: number;
    cache_read?: number;
    cache_write?: number;
    reasoning?: number;
    total?: number;
  };
  correlation: {
    prompt_id: string | null;
    tool_use_id: string | null;
    agent_id: string | null;
    agent_type: string | null;
    request_id?: string;
  };
  tool: { name: string; category: string; target: string | null; mcp_server: string | null } | null;
  outcome: { status: "ok" | "error"; duration_ms: number | null; error: string | null } | null;
  privacy: {
    content_captured: boolean;
    redactions: number;
    detector_hits: { rule: string; count: number }[] | null;
  };
  content?: { prompt?: string; tool_input?: unknown };
  provider_data: Record<string, unknown> | null;
  findings?: {
    fingerprint: string;
    rule: string;
    category: string;
    severity: string;
    source: string;
    evidence: string;
  }[];
}

export interface Row {
  event: Envelope;
  nested: boolean;
  status?: string;
  duration_ms?: number;
  detail?: string;
  injected?: boolean;
}

/** Token counts and two cost estimates. Neither is billing. */
export interface Totals {
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  reported_estimate_usd: number;
  table_estimate_usd: number;
  estimate_usd: number;
  requests_without_estimate: number;
  requests_without_reported_estimate: number;
  requests_without_table_price: number;
}

export interface Group extends Totals {
  provider?: string;
  key: string;
  label?: string;
}

export interface Report {
  by_provider: Group[];
  total: Totals;
  by_day: Group[];
  by_week: Group[];
  by_model: Group[];
  by_project: Group[];
  by_session: Group[];
}

export interface Coverage {
  sessions_with_usage: number;
  sessions_without_usage: number;
}

export interface Rates {
  input: number;
  output: number;
  cache_read: number;
  cache_write_5m: number;
  cache_write_1h: number;
}

export interface Price extends Rates {
  long_prompt?: Rates & { over_tokens: number };
  source_url: string;
  effective_date: string;
}

export interface Overview {
  days: number;
  activity: { sessions: number; prompts: number; tools: number; errors: number };
  usage: Totals;
  coverage: Coverage;
  by_day: Group[];
  top_tools: { tool: string; count: number }[];
  recent: Session[];
}

export interface Sessions {
  sessions: Session[];
  more: boolean;
}

export interface SessionDetail {
  session: Session;
  usage: Report;
}

export interface SessionEvents {
  rows: Row[];
  findings: Record<string, Finding[]>;
}

export interface Usage {
  days: number;
  report: Report;
  coverage: Coverage;
  prices: Record<string, Price>;
  price_warning?: string;
}

export type Severity = "critical" | "high" | "medium" | "low" | "info";

export interface Finding {
  id: string;
  session_id: string;
  event_id: string;
  time: string;
  rule: string;
  category: "secret" | "dangerous_command" | "sensitive_file";
  severity: Severity;
  source: string;
  tool?: string;
  evidence: string;
  status: "open" | "acknowledged" | "dismissed";
  outcome?: "ran" | "failed" | "rejected" | "no result" | "blocked" | "warned";
}

export interface Findings {
  findings: Finding[];
  more: boolean;
  remediations: Record<string, string>;
}

export interface DiffPart {
  text: string;
  truncated: boolean;
}

export interface Diff {
  reason?: string;
  root?: string;
  start?: string;
  end?: string;
  committed?: DiffPart;
  working?: DiffPart;
  working_reason?: string;
  untracked: string[];
  omitted: string[];
}

export interface Match {
  event: Envelope;
  project?: string;
  severities: Severity[];
}

export interface Search {
  matches: Match[];
  more: boolean;
  options: { tools: string[]; projects: string[] };
  kinds: string[];
}

export interface ApiError {
  error: string;
}

export interface Capability {
  name: string;
  support: "yes" | "partial" | "no";
  note?: string;
}

export interface ProvidersResponse {
  providers: { id: string; command: string; name: string; capabilities: Capability[] }[];
}

export interface WorkstationResponse {
  workstation: { hostname: string; os: string; arch: string; updated_at: string } | null;
  installations: {
    provider: string;
    settings_file: string;
    binary: string;
    events: string[];
    agent_version?: string;
    installed_at: string;
    updated_at: string;
  }[];
}

export type PromptPolicy = "skip" | "warn" | "block";

export interface SettingsResponse {
  capture_prompts: boolean;
  prompt_policy: PromptPolicy;
  notices: boolean;
  policy_agents: string[];
  warning?: string;
}

export interface AgentSummary {
  info: ProvidersResponse["providers"][number];
  activity: Overview["activity"];
  usage: Totals;
  findings: number;
}

export interface AgentsResponse {
  days: number;
  agents: AgentSummary[];
}
