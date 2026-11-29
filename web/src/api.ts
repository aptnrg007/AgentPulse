import { createContext, useContext, useEffect, useState } from "react";
import type { ApiError } from "./types/api";

/** Counts up as new events arrive, so that pages reload their data. */
export const Revision = createContext(0);

export type Loaded<T> =
  | { state: "loading" }
  | { state: "error"; message: string }
  | { state: "ready"; data: T };

export async function get<T>(path: string, signal: AbortSignal): Promise<T> {
  const response = await fetch(path, { signal });
  if (response.status === 401) {
    throw new Error("Not signed in. Open the URL that `agentpulse serve` printed.");
  }
  const body: unknown = await response.json();
  if (!response.ok) throw new Error((body as ApiError).error);
  return body as T;
}

export async function post<T>(path: string, value: unknown): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(value),
  });
  if (response.status === 401) {
    throw new Error("Not signed in. Open the URL that `agentpulse serve` printed.");
  }
  const body: unknown = await response.json();
  if (!response.ok) throw new Error((body as ApiError).error);
  return body as T;
}

/** Fetches path, again whenever new events arrive. Old data stays on screen meanwhile. */
export function useApi<T>(path: string): Loaded<T> {
  const revision = useContext(Revision);
  const [result, setResult] = useState<{ path: string; loaded: Loaded<T> }>({
    path,
    loaded: { state: "loading" },
  });

  useEffect(() => {
    const abort = new AbortController();
    get<T>(path, abort.signal).then(
      (data) => setResult({ path, loaded: { state: "ready", data } }),
      (error: unknown) => {
        if (abort.signal.aborted) return;
        const message =
          error instanceof TypeError ? "Cannot reach `agentpulse serve`. Is it running?" : String(error);
        setResult({ path, loaded: { state: "error", message } });
      },
    );
    return () => abort.abort();
  }, [path, revision]);

  // Never show one page's data under another's address.
  return result.path === path ? result.loaded : { state: "loading" };
}

/** Listens for new events. At most one reload per second, however many arrive. */
export function useLiveRevision(): { revision: number; live: boolean } {
  const [revision, setRevision] = useState(0);
  const [live, setLive] = useState(false);
  useEffect(() => {
    const source = new EventSource("/api/events/stream");
    let pending: number | undefined;
    source.onopen = () => setLive(true);
    source.onerror = () => setLive(false);
    source.onmessage = () => {
      pending ??= window.setTimeout(() => {
        pending = undefined;
        setRevision((n) => n + 1);
      }, 1000);
    };
    return () => {
      source.close();
      window.clearTimeout(pending);
    };
  }, []);
  return { revision, live };
}
