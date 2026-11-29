import { useState } from "react";
import { post, useApi } from "../api";
import { Async, Card } from "../components";
import type { SettingsResponse } from "../types/api";

function Prompts({ loaded }: { loaded: SettingsResponse }) {
  // What a save returned, once there has been one.
  const [saved, setSaved] = useState<SettingsResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const current = saved ?? loaded;

  const save = (on: boolean) => {
    setBusy(true);
    setError("");
    post<SettingsResponse>("/api/settings", { capture_prompts: on })
      .then(setSaved, (e: unknown) => setError(String(e)))
      .finally(() => setBusy(false));
  };

  return (
    <>
      <label>
        <input type="checkbox" checked={current.capture_prompts} disabled={busy}
          onChange={(e) => save(e.target.checked)} />{" "}
        Store prompt text
      </label>
      <p className="muted small">
        Secrets are redacted by pattern before anything is written. A secret that no pattern
        recognises is stored as written. Turning this off keeps the prompts already stored.
      </p>
      {current.warning && <p role="alert">{current.warning}</p>}
      {error && <p role="alert">{error}</p>}
    </>
  );
}

export function Settings() {
  const value = useApi<SettingsResponse>("/api/settings");
  return (
    <Card title="Privacy">
      <Async value={value}>{(d) => <Prompts loaded={d} />}</Async>
    </Card>
  );
}
