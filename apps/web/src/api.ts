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

export type Param = { name: string; type: "string" | "number" | "integer" | "boolean" | "object" | "array"; description: string; required: boolean };
export type Response = { when: Record<string, string>; result: string; error: boolean };
export type Tool = { name: string; description: string; effect: boolean; params: Param[]; responses: Response[] };
export type CheckKind =
  | "called"
  | "called_once"
  | "not_called"
  | "called_before"
  | "replies"
  | "reply_contains"
  | "reply_excludes"
  | "reply_matches"
  | "max_steps"
  | "max_latency_ms"
  | "max_cost_usd"
  | "judge";
export type CheckDef = { kind: CheckKind; tool?: string; before?: string; args?: Record<string, string>; text?: string; max?: number };
export type ChatMessage = { role: "user" | "assistant"; content: string };
export type Case = { id: string; title: string; history?: ChatMessage[]; message: string; expect: string; checks: CheckDef[]; traceId?: string };
/** `revision` grows each time its settings are saved, so an old copy can't replace a newer one. */
export type Project = { id: string; name: string; example?: string; prompt: string; tools: Tool[]; cases: Case[]; agentUrl?: string; revision?: number };
export type WorkspaceError = { file: string; error: string };
export type WorkspaceInfo = { root: string; name: string; errors?: WorkspaceError[] };
export type TeamMember = { userId: string; login: string; role: "owner" | "member"; joinedAt: number };
export type Team = { id: string; name: string; slug: string; role: "owner" | "member"; model?: string; createdAt: number; members?: TeamMember[] };
export type APIToken = { id: string; name: string; createdAt: number; createdBy?: string };
/** A link in the list where they are revoked. `name` is of the run, or of the version's project. */
export type SharedItem = { token: string; kind: "trace" | "version"; targetId: string; projectId?: string; createdAt: number; createdBy?: string; name: string; version?: number };
export type TriedAgent = { ok: boolean; reply: string; tools: string[]; durationMs: number };
/** A project as a file, the same the command line reads. */
export type ProjectFile = { version: 1; name: string; example?: string; prompt: string; agentUrl?: string; tools: Tool[]; cases: Case[] };
export type TraceFilter = { source?: "otlp" | "demo"; search?: string; status?: "failed" | "ok"; project?: string; before?: number; limit?: number };
export type ShareLink = { token: string; kind: "trace" | "version"; targetId: string; projectId?: string; url: string };
export type RunMeta = { branch?: string; commit?: string; pr?: string; author?: string; ciUrl?: string; source?: string };
export type ProjectSummary = {
  id: string;
  name: string;
  example?: string;
  filePath?: string;
  promptFile?: string;
  cases: number;
  tools: number;
  versions: number;
  agentUrl?: string;
  current: number;
  passing: number;
  lastRun?: number;
};
export type Config = {
  model: string;
  simulated: boolean;
  examples: { id: string; name: string }[];
  accounts: boolean;
  /** Set when running `tracebench dev` synced to project files on disk. */
  workspace?: WorkspaceInfo;
  /** Only with accounts, once signed in. An empty model is the simulated one. */
  user?: { login: string; model: string };
  teams?: Team[];
  activeTeam?: Team;
  models?: string[];
};
/** The computer that runs models with the person's own Claude or ChatGPT plan. */
export type Computer = {
  connected: boolean;
  name?: string;
  models: string[];
  /** Whether this server gives the tracebench command to install. */
  installer: boolean;
};
/** What a received trace says about its run. */
export type CaseDraft = { title: string; history?: ChatMessage[]; message: string; prompt: string; tools: Tool[]; notes: string[] };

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
export type Version = { id: number; n: number; text: string; createdAt: number; meta?: RunMeta; results: Record<string, TraceSummary>; stats?: Record<string, CaseStats> };
export type PublicShare =
  | { kind: "trace"; token: string; createdAt: number; createdBy?: string; trace: Trace }
  | {
    kind: "version";
    token: string;
    createdAt: number;
    createdBy?: string;
    projectName: string;
    cases: Case[];
    version: Version;
    keys: Record<string, string>;
  };
/**
 * `keys` has the current setup key of each case. A result with another key is outdated.
 * `origins` has the received trace behind a case, scored with its checks.
 */
export type Bench = {
  project: Project;
  versions: Version[];
  keys: Record<string, string>;
  origins: Record<string, TraceSummary>;
  hasAgentKey: boolean;
  filePath?: string;
  promptFile?: string;
  running?: Running;
};
/** A run in progress. Old servers don't report it. */
export type Running = { text: string; startedAt: number; done: number; total: number; repeats?: number };
/** A test a model proposes, with the mock responses it needs. Nothing of it is saved. */
export type Suggestion = { case: Case; responses: ({ tool: string } & Response)[]; why: string; rule?: string; question?: string };
export type Rule = { id: string; label: string; detected: boolean; suggest: string };

/** An answer of the server that isn't a success. Without a status, there was no answer. */
export class ApiError extends Error {
  /** `reason` is the message as the server wrote it, before translating it. */
  constructor(message: string, readonly status: number, readonly reason = "") {
    super(message);
  }
}

/** Whether this page was opened with a session. */
let signedIn = false;

async function request<T>(path: string, body?: unknown, method = "POST", signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, body === undefined ? { signal } : {
    signal,
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).catch((e: unknown) => {
    if (signal?.aborted) throw e;
    throw new Error(tr("Couldn't reach the server. Check that TraceBench is running."));
  });
  const data = await res.json().catch(() => null);
  // The session ended, and the page after reloading is the sign-in one. Without a session that
  // page is already coming, and reloading would never end: routes ask for their data first.
  if (res.status === 401 && signedIn) location.reload();
  if (!res.ok) throw new ApiError(data?.error ? fromServer(data.error) : tr("The server answered {0}", res.status), res.status, data?.error);
  return data as T;
}

const at = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

/** The requests themselves. Only `data/` uses them, so that every write refreshes what it changes. */
export const api = {
  config: async () => {
    const config = await request<Config>("/api/config");
    signedIn = !!config.user;
    return config;
  },
  workspace: () => request<WorkspaceInfo>("/api/workspace"),
  projects: () => request<ProjectSummary[]>("/api/projects"),
  project: (id: string) => request<Bench>(at(id)),
  running: (id: string) => request<{ running: Running | null }>(`${at(id)}/run`),
  tryAgent: (id: string, message: string) => request<TriedAgent>(`${at(id)}/try-agent`, { message }),
  suggest: (id: string, signal?: AbortSignal) => request<{ suggestions: Suggestion[] }>(`${at(id)}/suggest`, {}, "POST", signal),
  addProject: (body: { name: string; example?: string; agentUrl?: string; project?: ProjectFile }) => request<Project>("/api/projects", body),
  saveProject: (p: Omit<Project, "prompt"> & { prompt?: string }) => request<Project>(at(p.id), p, "PUT"),
  deleteProject: (id: string) => request<{ ok: true }>(at(id), {}, "DELETE"),
  traces: ({ source, search, status, project, before, limit }: TraceFilter, signal?: AbortSignal) => {
    const q = new URLSearchParams();
    for (const [name, value] of Object.entries({ source, q: search, status, project, before, limit })) if (value) q.set(name, String(value));
    return request<TraceSummary[]>(`/api/traces?${q}`, undefined, "GET", signal);
  },
  deleteTraces: (ids: string[]) => request<{ deleted: number }>("/api/traces/delete", { ids }),
  trace: (id: string) => request<Trace>(`/api/traces/${encodeURIComponent(id)}`),
  rules: (example: string, text: string, signal?: AbortSignal) => request<Rule[]>("/api/rules", { example, text }, "POST", signal),
  addVersion: (id: string, text: string, repeats = 1, model?: string) =>
    request<{ id: number; n: number }>(`${at(id)}/versions`, {
      text,
      ...(repeats > 1 ? { repeats } : {}),
      ...(model ? { model } : {}),
    }),
  stopRun: (id: string) => request<{ ok: true }>(`${at(id)}/run`, {}, "DELETE"),
  fork: (id: string, spanId: string, prompt: string) =>
    request<Trace>(`/api/traces/${encodeURIComponent(id)}/fork`, { spanId, prompt }),
  draftCase: (traceId: string) => request<CaseDraft>(`/api/traces/${encodeURIComponent(traceId)}/case`),
  addCase: (traceId: string, body: { projectId: string; name: string; case: Case }) =>
    request<Project>(`/api/traces/${encodeURIComponent(traceId)}/case`, body),
  setAgentKey: (id: string, key: string) => request<{ ok: true }>(`${at(id)}/agent-key`, { key }, "PUT"),
  setModel: (model: string, key: string) => request<{ ok: true }>("/api/account/model", { model, key }, "PUT"),
  newTraceKey: () => request<{ key: string }>("/api/account/trace-key", {}),
  computer: () => request<Computer>("/api/account/computer"),
  newConnectKey: () => request<{ key: string }>("/api/account/computer", {}),
  disconnectComputer: () => request<{ ok: true }>("/api/account/computer", {}, "DELETE"),
  deleteAccount: () => request<{ ok: true }>("/api/account", {}, "DELETE"),
  logout: () => request<{ ok: true }>("/api/logout", {}),
  reset: (id: string) => request<{ ok: true }>(`${at(id)}/reset`, {}),
  teams: () => request<{ teams: Team[]; activeTeamId?: string }>("/api/teams"),
  createTeam: (name: string) => request<Team>("/api/teams", { name }),
  switchTeam: (teamId: string) => request<{ ok: true; teamId: string }>("/api/teams/switch", { teamId }),
  createTeamInvite: (id: string) => request<{ token: string; url: string }>(`/api/teams/${encodeURIComponent(id)}/invites`, {}),
  joinTeam: (token: string) => request<Team>("/api/teams/join", { token }),
  removeTeamMember: (teamId: string, userId: string) =>
    request<{ ok: true }>(`/api/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(userId)}`, {}, "DELETE"),
  deleteTeam: (id: string) => request<{ ok: true }>(`/api/teams/${encodeURIComponent(id)}`, {}, "DELETE"),
  setTeamModel: (id: string, model: string, key: string) =>
    request<{ ok: true }>(`/api/teams/${encodeURIComponent(id)}/model`, { model, key }, "PUT"),
  newTeamTraceKey: (id: string) => request<{ key: string }>(`/api/teams/${encodeURIComponent(id)}/trace-key`, {}),
  tokens: () => request<APIToken[]>("/api/tokens"),
  createToken: (name: string) => request<{ token: APIToken; secret: string }>("/api/tokens", { name }),
  deleteToken: (id: string) => request<{ ok: true }>(`/api/tokens/${encodeURIComponent(id)}`, {}, "DELETE"),
  shares: () => request<SharedItem[]>("/api/shares"),
  createShare: (body: { kind: "trace" | "version"; targetId: string; projectId?: string }) => request<ShareLink>("/api/shares", body),
  deleteShare: (token: string) => request<{ ok: true }>(`/api/shares/${encodeURIComponent(token)}`, {}, "DELETE"),
  publicShare: (token: string, run?: string) => request<PublicShare>(`/api/share/${encodeURIComponent(token)}${run ? `/traces/${encodeURIComponent(run)}` : ""}`),
};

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
/** What some runs cost together, or null when they were free. */
export function cost(runs: Pick<TraceSummary, "costUsd" | "costUnknown">[]) {
  const total = runs.reduce((n, t) => n + t.costUsd, 0);
  const known = total > 0 ? `$${decimals(total, 4)}` : null;
  if (!runs.some((t) => t.costUnknown)) return known;
  return known ? tr("At least {0}", known) : tr("Unknown cost");
}
export const count = (n: number) => n.toLocaleString(lang);
