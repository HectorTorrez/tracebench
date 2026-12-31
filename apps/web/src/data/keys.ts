import type { TraceFilter } from "../api";

export const keys = {
  config: ["config"],
  files: ["files"],
  projects: {
    all: ["projects"],
    list: ["projects", "list"],
    details: ["projects", "detail"],
    detail: (id: string) => ["projects", "detail", id],
    progress: (id: string) => ["projects", "progress", id],
    run: (id: string) => ["projects", "run", id],
  },
  traces: {
    all: ["traces"],
    lists: ["traces", "list"],
    pages: ["traces", "list", "pages"],
    page: (filter: TraceFilter) => ["traces", "list", "pages", filter],
    found: (search: string) => ["traces", "list", "found", search],
    arriving: ["traces", "list", "arriving"],
    detail: (id: string) => ["traces", "detail", id],
    draft: (id: string) => ["traces", "draft", id],
    fork: (id: string) => ["traces", "fork", id],
  },
  rules: (example: string, text: string) => ["rules", example, text],
  computer: ["computer"],
  teams: ["teams"],
  tokens: ["tokens"],
  shares: ["shares"],
  publicShare: (token: string, run?: string) => (run ? ["public-share", token, run] : ["public-share", token]),
} as const;
