import { fromServer, lang, tr } from "./i18n";

export type Check = { kind?: string; label: string; pass: boolean; got: string; spanId?: string };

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
  costUnknown?: boolean;
  attrs?: Record<string, string>;
  inherited?: boolean;
};

export type TestedRef = { projectId: string; projectName: string; caseId: string };

export type TraceSummary = {
  id: string;
  name: string;
  source: "demo" | "otlp";
  service?: string;
  testedBy?: TestedRef;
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
export type Case = { id: string; title: string; history?: ChatMessage[]; message: string; expect: string; checks: CheckDef[]; tags?: string[]; traceId?: string };
export type Monitor = { service?: string; checks?: CheckDef[]; webhookUrl?: string };
export type Project = { id: string; name: string; example?: string; prompt: string; tools: Tool[]; cases: Case[]; agentUrl?: string; judgeModel?: string; monitor?: Monitor; revision?: number };
export type WorkspaceError = { file: string; error: string };
export type WorkspaceInfo = { root: string; name: string; errors?: WorkspaceError[] };
export type TeamMember = { userId: string; login: string; role: "owner" | "member"; joinedAt: number };
export type Team = { id: string; name: string; slug: string; role: "owner" | "member"; model?: string; baseUrl?: string; createdAt: number; members?: TeamMember[] };
export type APIToken = { id: string; name: string; createdAt: number; createdBy?: string };
export type SharedItem = { token: string; kind: "trace" | "version"; targetId: string; projectId?: string; createdAt: number; createdBy?: string; name: string; version?: number };
export type TriedAgent = { ok: boolean; reply: string; tools: string[]; durationMs: number };
export type ProjectFile = { version: 1; name: string; example?: string; prompt: string; agentUrl?: string; judgeModel?: string; monitor?: Monitor; tools: Tool[]; cases: Case[] };
export type TraceFilter = { source?: "otlp" | "demo"; service?: string; search?: string; status?: "failed" | "ok"; project?: string; before?: number; limit?: number };
export type ShareLink = { token: string; kind: "trace" | "version"; targetId: string; projectId?: string; url: string };
export type RunMeta = { branch?: string; commit?: string; pr?: string; author?: string; ciUrl?: string; source?: string; label?: string; pinned?: boolean };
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
  workspace?: WorkspaceInfo;
  user?: { login: string; model: string };
  teams?: Team[];
  activeTeam?: Team;
  models?: string[];
  availableModels?: string[];
  baseUrl?: string;
};
export type Computer = {
  connected: boolean;
  name?: string;
  models: string[];
  installer: boolean;
};
export type CaseDraft = { title: string; history?: ChatMessage[]; message: string; prompt: string; tools: Tool[]; notes: string[] };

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
export type Running = { text: string; startedAt: number; done: number; total: number; repeats?: number };
export type Suggestion = { case: Case; responses: ({ tool: string } & Response)[]; why: string; rule?: string; question?: string };
export type PromptFix = { prompt: string; summary: string };
export type Rule = { id: string; label: string; detected: boolean; suggest: string };

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly reason = "") {
    super(message);
  }
}

let signedIn = false;
let reloading = false;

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
  if (res.status === 401 && signedIn) {
    if (!reloading) {
      reloading = true;
      location.reload();
    }
    return new Promise<T>(() => {});
  }
  if (!res.ok) throw new ApiError(data?.error ? fromServer(data.error) : tr("The server answered {0}", res.status), res.status, data?.error);
  return data as T;
}

const at = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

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
  suggestFix: (id: string, prompt: string) => request<PromptFix>(`${at(id)}/suggest-fix`, { prompt }),
  addProject: (body: { name: string; example?: string; agentUrl?: string; project?: ProjectFile }) => request<Project>("/api/projects", body),
  saveProject: (p: Omit<Project, "prompt"> & { prompt?: string }) => request<Project>(at(p.id), p, "PUT"),
  deleteProject: (id: string) => request<{ ok: true }>(at(id), {}, "DELETE"),
  traces: ({ source, service, search, status, project, before, limit }: TraceFilter, signal?: AbortSignal) => {
    const q = new URLSearchParams();
    for (const [name, value] of Object.entries({ source, service, q: search, status, project, before, limit })) if (value) q.set(name, String(value));
    return request<TraceSummary[]>(`/api/traces?${q}`, undefined, "GET", signal);
  },
  deleteTraces: (ids: string[]) => request<{ deleted: number }>("/api/traces/delete", { ids }),
  trace: (id: string) => request<Trace>(`/api/traces/${encodeURIComponent(id)}`),
  rules: (example: string, text: string, signal?: AbortSignal) => request<Rule[]>("/api/rules", { example, text }, "POST", signal),
  addVersion: (id: string, text: string, repeats = 1, model?: string, caseIds?: string[]) =>
    request<{ id: number; n: number }>(`${at(id)}/versions`, {
      text,
      ...(repeats > 1 ? { repeats } : {}),
      ...(model ? { model } : {}),
      ...(caseIds && caseIds.length > 0 ? { caseIds } : {}),
    }),
  updateVersion: (id: string, vid: number, body: { label?: string; pinned?: boolean }) =>
    request<{ ok: true }>(`${at(id)}/versions/${vid}`, body, "PUT"),
  stopRun: (id: string) => request<{ ok: true }>(`${at(id)}/run`, {}, "DELETE"),
  fork: (id: string, spanId: string, prompt: string) =>
    request<Trace>(`/api/traces/${encodeURIComponent(id)}/fork`, { spanId, prompt }),
  draftCase: (traceId: string) => request<CaseDraft>(`/api/traces/${encodeURIComponent(traceId)}/case`),
  previewChecks: (traceId: string, checks: CheckDef[], signal?: AbortSignal) =>
    request<{ checks: Check[]; pass: boolean }>(`/api/traces/${encodeURIComponent(traceId)}/preview-checks`, { checks }, "POST", signal),
  addCase: (traceId: string, body: { projectId: string; name: string; case: Case }) =>
    request<Project>(`/api/traces/${encodeURIComponent(traceId)}/case`, body),
  setAgentKey: (id: string, key: string) => request<{ ok: true }>(`${at(id)}/agent-key`, { key }, "PUT"),
  setModel: (model: string, key: string, baseUrl?: string) => request<{ ok: true }>("/api/account/model", { model, key, ...(baseUrl ? { baseUrl } : {}) }, "PUT"),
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
  setTeamModel: (id: string, model: string, key: string, baseUrl?: string) =>
    request<{ ok: true }>(`/api/teams/${encodeURIComponent(id)}/model`, { model, key, ...(baseUrl ? { baseUrl } : {}) }, "PUT"),
  newTeamTraceKey: (id: string) => request<{ key: string }>(`/api/teams/${encodeURIComponent(id)}/trace-key`, {}),
  tokens: () => request<APIToken[]>("/api/tokens"),
  createToken: (name: string) => request<{ token: APIToken; secret: string }>("/api/tokens", { name }),
  deleteToken: (id: string) => request<{ ok: true }>(`/api/tokens/${encodeURIComponent(id)}`, {}, "DELETE"),
  shares: () => request<SharedItem[]>("/api/shares"),
  createShare: (body: { kind: "trace" | "version"; targetId: string; projectId?: string }) => request<ShareLink>("/api/shares", body),
  deleteShare: (token: string) => request<{ ok: true }>(`/api/shares/${encodeURIComponent(token)}`, {}, "DELETE"),
  publicShare: (token: string, run?: string) => request<PublicShare>(`/api/share/${encodeURIComponent(token)}${run ? `/traces/${encodeURIComponent(run)}` : ""}`),
};

export const traceEnv = (key?: string) => [
  `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${location.origin}/v1/traces`,
  "OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf",
  ...(key ? [`OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20${key}`] : []),
].join("\n");

export const drafts = {
  get: (id: string) => {
    try {
      return sessionStorage.getItem(`draft:${id}`);
    } catch {
      return null;
    }
  },
  set: (id: string, text: string) => {
    try {
      sessionStorage.setItem(`draft:${id}`, text);
    } catch {}
  },
  delete: (id: string) => {
    try {
      sessionStorage.removeItem(`draft:${id}`);
    } catch {}
  },
};

export const passed = (t: TraceSummary) => t.checks.length > 0 && t.checks.every((c) => c.pass);
export const modelOf = (t: TraceSummary) => t.model ?? "sim-1 (simulated)";
const decimals = (n: number, digits: number) => n.toLocaleString(lang, { minimumFractionDigits: digits, maximumFractionDigits: digits });
export const ms = (n: number) => (n >= 1000 ? `${decimals(n / 1000, 2)} s` : `${Math.round(n)} ms`);
export function ago(at: number) {
  const min = Math.floor((Date.now() - at) / 60_000);
  if (min < 1) return tr("just now");
  if (min < 60) return tr("{0} min ago", min);
  if (min < 24 * 60) return tr("{0} h ago", Math.floor(min / 60));
  return new Date(at).toLocaleDateString(lang, { month: "short", day: "numeric", year: min > 300 * 24 * 60 ? "numeric" : undefined });
}
export function cost(runs: Pick<TraceSummary, "costUsd" | "costUnknown">[]) {
  const total = runs.reduce((n, t) => n + t.costUsd, 0);
  const known = total > 0 ? `$${decimals(total, 4)}` : null;
  if (!runs.some((t) => t.costUnknown)) return known;
  return known ? tr("At least {0}", known) : tr("Unknown cost");
}
export const count = (n: number) => n.toLocaleString(lang);
