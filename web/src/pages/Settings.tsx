import { useState } from "react";
import { post, useApi } from "../api";
import { Async, Card } from "../components";
import type { PromptPolicy, SettingsResponse } from "../types/api";

const modes: { mode: PromptPolicy; label: string; meaning: string }[] = [
  { mode: "skip", label: "Skip", meaning: "Nothing is stopped. Findings are still recorded." },
  { mode: "warn", label: "Warn", meaning: "The prompt is sent, with a warning." },
  { mode: "block", label: "Block", meaning: "The prompt is rejected before the model processes it." },
];

type Change = { capture_prompts: boolean } | { prompt_policy: PromptPolicy } | { notices: boolean };

function Controls({ loaded }: { loaded: SettingsResponse }) {
  // What a save returned, once there has been one.
  const [saved, setSaved] = useState<SettingsResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const current = saved ?? loaded;

  const save = (change: Change) => {
    setBusy(true);
    setError("");
    post<SettingsResponse>("/api/settings", change)
      .then(setSaved, (e: unknown) => setError(String(e)))
      .finally(() => setBusy(false));
  };

  return (
    <>
      {current.warning && <p role="alert">{current.warning}</p>}
      {error && <p role="alert">{error}</p>}

      <Card title="Prompts containing a secret">
        {modes.map(({ mode, label, meaning }) => (
          <p key={mode}>
            <label>
              <input type="radio" name="prompt-policy" checked={current.prompt_policy === mode} disabled={busy}
                onChange={() => save({ prompt_policy: mode })} />{" "}
              <strong>{label}</strong>: {meaning}
            </label>
          </p>
        ))}
        <p className="muted small">
          Warn and block apply to {current.policy_agents.join(", ") || "no agent yet"}, from the next prompt.
          This is a safety net, not a security control: a secret no pattern recognises goes through, and so
          does any prompt if AgentPulse fails or is too slow.
        </p>
      </Card>

      <Card title="Notices">
        <label>
          <input type="checkbox" checked={current.notices} disabled={busy}
            onChange={(e) => save({ notices: e.target.checked })} />{" "}
          Tell me inside the agent about high and critical findings
        </label>
        <p className="muted small">
          A message when a tool call is about to run or a prompt is submitted, in{" "}
          {current.policy_agents.join(", ") || "no agent yet"}. Nothing is blocked or approved.
        </p>
      </Card>

      <Card title="Prompt storage">
        <label>
          <input type="checkbox" checked={current.capture_prompts} disabled={busy}
            onChange={(e) => save({ capture_prompts: e.target.checked })} />{" "}
          Store prompt text
        </label>
        <p className="muted small">
          Secrets are redacted by pattern before anything is written. A secret that no pattern
          recognises is stored as written. Turning this off keeps the prompts already stored.
        </p>
      </Card>
    </>
  );
}

export function Settings() {
  const value = useApi<SettingsResponse>("/api/settings");
  return <Async value={value}>{(d) => <Controls loaded={d} />}</Async>;
}
