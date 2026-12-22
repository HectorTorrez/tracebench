import { useQuery } from "@tanstack/react-query";
import { fromServer, lang, tr } from "./i18n";

export type Check = { label: string; pass: boolean; got: string; spanId?: string };

export type Span = {
  id: string;
  parentId: string;
  name: string;
  kind: "agent" | "llm" | "tool" | "other";
  startMs: number;
  endMs: number;
  status: "ok" | "error";
  input: string;
  output: string;
  tokensIn: number;
  tokensOut: number;
  costUsd: number;
  /** The model has no known price, so costUsd falls short. */
  costUnknown?: boolean;
  attrs?: Record<string, string>;
  inherited?: boolean;
};

export type TraceSummary = {
  id: string;
  name: string;
  source: "demo" | "otlp";
  projectId?: string;
  caseId?: string;
  promptId?: number;
  promptText?: string;
  model?: string;
  setupKey?: string;
  attempt?: number;
  forkedFrom?: string;
  forkSpan?: string;
  createdAt: number;
  durationMs: number;
  tokensIn: number;
  tokensOut: number;
  costUsd: number;
  /** The model has no known price, so costUsd falls short. */
  costUnknown?: boolean;
  spanCount: number;
  status: "ok" | "error";
  checks: Check[];
};

export type Param = { name: string; type: "string" | "number" | "integer" | "boolean"; description: string; required: boolean };
export type Response = { when: Record<string, string>; result: string; error: boolean };
export type Tool = { name: string; description: string; effect: boolean; params: Param[]; responses: Response[] };
export type CheckKind = "called" | "called_once" | "not_called" | "replies" | "reply_contains" | "reply_excludes";
export type CheckDef = { kind: CheckKind; tool?: string; args?: Record<string, string>; text?: string };
export type Case = { id: string; title: string; message: string; expect: string; checks: CheckDef[]; traceId?: string };
/** `revision` grows each time its settings are saved, so an old copy can't replace a newer one. */
export type Project = { id: string; name: string; example?: string; prompt: string; tools: Tool[]; cases: Case[]; agentUrl?: string; revision?: number };
export type ProjectSummary = { id: string; name: string; example?: string; cases: number; tools: number; versions: number; agentUrl?: string; current: number; passing: number; lastRun?: number };
export type Config = {
  model: string;
  simulated: boolean;
  examples: { id: string; name: string }[];
  accounts: boolean;
  /** Only with accounts, once signed in. An empty model is the simulated one. */
  user?: { login: string; model: string };
  models?: string[];
};
/** What a received trace says about its run. */
export type CaseDraft = { title: string; message: string; prompt: string; tools: Tool[]; notes: string[] };

/** What a run used, kept as it was even if the project changes later. */
export type Setup = { example?: string; tools: Tool[]; case: Case; agentUrl?: string };
export type Trace = TraceSummary & { spans: Span[]; setup?: Setup };
export type Attempt = { id: string; pass: boolean; failed?: Check };
export type CaseStats = {
  passed: number;
  total: number;
  durationMs: number;
  tokensIn: number;
  tokensOut: number;
  costUsd: number;
  costUnknown?: boolean;
  attempts?: Attempt[];
};
export type Version = { id: number; n: number; text: string; createdAt: number; results: Record<string, TraceSummary>; stats?: Record<string, CaseStats> };
/**
 * `keys` has the current setup key of each case. A result with another key is outdated.
 * `origins` has the received trace behind a case, scored with its checks.
 */
export type Bench = { project: Project; versions: Version[]; keys: Record<string, string>; origins: Record<string, TraceSummary>; hasAgentKey: boolean; running?: Running };
/** A run in progress. Old servers don't report it. */
export type Running = { text: string; startedAt: number; done: number; total: number; repeats?: number };
export type Rule = { id: string; label: string; detected: boolean; suggest: string };

/** An answer of the server that isn't a success. Without a status, there was no answer. */
export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

async function request<T>(path: string, body?: unknown, method = "POST"): Promise<T> {
  const res = await fetch(path, body === undefined ? undefined : {
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).catch(() => {
    throw new Error(tr("Couldn't reach the server. Check that TraceBench is running."));
  });
  const data = await res.json().catch(() => null);
  // The session ended, and the page after reloading is the sign-in one.
  if (res.status === 401) location.reload();
  if (!res.ok) throw new ApiError(data?.error ? fromServer(data.error) : tr("The server answered {0}", res.status), res.status);
  return data as T;
}

const at = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

export const api = {
  config: () => request<Config>("/api/config"),
  projects: () => request<ProjectSummary[]>("/api/projects"),
  project: (id: string) => request<Bench>(at(id)),
  addProject: (body: { name: string; example?: string; agentUrl?: string }) => request<Project>("/api/projects", body),
  saveProject: (p: Omit<Project, "prompt"> & { prompt?: undefined }) => request<Project>(at(p.id), p, "PUT"),
  deleteProject: (id: string) => request<{ ok: true }>(at(id), {}, "DELETE"),
  traces: (source: "otlp" | "demo", before?: number) => request<TraceSummary[]>(`/api/traces?source=${source}${before ? `&before=${before}` : ""}`),
  trace: (id: string) => request<Trace>(`/api/traces/${encodeURIComponent(id)}`),
  rules: (example: string, text: string) => request<Rule[]>("/api/rules", { example, text }),
  addVersion: (id: string, text: string, repeats = 1) =>
    request<{ id: number; n: number }>(`${at(id)}/versions`, repeats > 1 ? { text, repeats } : { text }),
  stopRun: (id: string) => request<{ ok: true }>(`${at(id)}/run`, {}, "DELETE"),
  fork: (id: string, spanId: string, prompt: string) =>
    request<Trace>(`/api/traces/${encodeURIComponent(id)}/fork`, { spanId, prompt }),
  draftCase: (traceId: string) => request<CaseDraft>(`/api/traces/${encodeURIComponent(traceId)}/case`),
  addCase: (traceId: string, body: { projectId: string; name: string; case: Case }) =>
    request<Project>(`/api/traces/${encodeURIComponent(traceId)}/case`, body),
  setAgentKey: (id: string, key: string) => request<{ ok: true }>(`${at(id)}/agent-key`, { key }, "PUT"),
  setModel: (model: string, key: string) => request<{ ok: true }>("/api/account/model", { model, key }, "PUT"),
  newTraceKey: () => request<{ key: string }>("/api/account/trace-key", {}),
  deleteAccount: () => request<{ ok: true }>("/api/account", {}, "DELETE"),
  logout: () => request<{ ok: true }>("/api/logout", {}),
  reset: (id: string) => request<{ ok: true }>(`${at(id)}/reset`, {}),
};

/** It only changes from the account page, which refreshes it. */
export const useConfigQuery = () => useQuery({ queryKey: ["config"], queryFn: api.config, staleTime: Infinity });
export const useConfig = () => useConfigQuery().data;

/** The settings an OpenTelemetry SDK needs to send traces here. */
export const traceEnv = (key?: string) => [
  `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${location.origin}/v1/traces`,
  "OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf",
  ...(key ? [`OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20${key}`] : []),
].join("\n");

/** Prompts being edited, by project or by the run they start from, so they survive a visit
 * to another page or a reload. */
export const drafts = {
  get: (id: string) => sessionStorage.getItem(`draft:${id}`),
  set: (id: string, text: string) => sessionStorage.setItem(`draft:${id}`, text),
  delete: (id: string) => sessionStorage.removeItem(`draft:${id}`),
};

export const passed = (t: TraceSummary) => t.checks.length > 0 && t.checks.every((c) => c.pass);
/** Runs saved before traces recorded their model were all simulated. */
export const modelOf = (t: TraceSummary) => t.model ?? "sim-1 (simulated)";
const decimals = (n: number, digits: number) => n.toLocaleString(lang, { minimumFractionDigits: digits, maximumFractionDigits: digits });
export const ms = (n: number) => (n >= 1000 ? `${decimals(n / 1000, 2)} s` : `${Math.round(n)} ms`);
/** "5 min ago" for recent times, a date for the rest. */
export function ago(at: number) {
  const min = Math.floor((Date.now() - at) / 60_000);
  if (min < 1) return tr("just now");
  if (min < 60) return tr("{0} min ago", min);
  if (min < 24 * 60) return tr("{0} h ago", Math.floor(min / 60));
  return new Date(at).toLocaleDateString(lang, { month: "short", day: "numeric", year: min > 300 * 24 * 60 ? "numeric" : undefined });
}
export const hostOf = (url: string) => {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
};
/** What some runs cost together, or null when they were free. */
export function cost(runs: Pick<TraceSummary, "costUsd" | "costUnknown">[]) {
  const total = runs.reduce((n, t) => n + t.costUsd, 0);
  const known = total > 0 ? `$${decimals(total, 4)}` : null;
  if (!runs.some((t) => t.costUnknown)) return known;
  return known ? tr("At least {0}", known) : tr("Unknown cost");
}
export const count = (n: number) => n.toLocaleString(lang);
