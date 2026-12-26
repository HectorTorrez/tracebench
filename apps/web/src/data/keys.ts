import type { TraceFilter } from "../api";

/**
 * Every key of the cache, by domain and from general to specific, so that a write can refresh
 * one thing (`projects.detail(id)`), one kind of thing (`traces.lists`) or a whole domain.
 */
export const keys = {
  config: ["config"],
  /** The project files on disk, with `tracebench dev`. */
  files: ["files"],
  projects: {
    all: ["projects"],
    list: ["projects", "list"],
    details: ["projects", "detail"],
    detail: (id: string) => ["projects", "detail", id],
    /** Apart from the detail, because refreshing one must not ask for the other. */
    progress: (id: string) => ["projects", "progress", id],
    /** Of the mutation that runs its tests, so any page can tell that it was sent. */
    run: (id: string) => ["projects", "run", id],
  },
  traces: {
    all: ["traces"],
    lists: ["traces", "list"],
    /** Its data comes in pages, unlike the other lists. */
    pages: ["traces", "list", "pages"],
    page: (filter: TraceFilter) => ["traces", "list", "pages", filter],
    found: (search: string) => ["traces", "list", "found", search],
    arriving: ["traces", "list", "arriving"],
    detail: (id: string) => ["traces", "detail", id],
    draft: (id: string) => ["traces", "draft", id],
    /** Of the mutation that tries another prompt. */
    fork: (id: string) => ["traces", "fork", id],
  },
  rules: (example: string, text: string) => ["rules", example, text],
  computer: ["computer"],
  teams: ["teams"],
  tokens: ["tokens"],
  shares: ["shares"],
  /** What anyone with the link sees, not the list of links. */
  publicShare: (token: string, run?: string) => (run ? ["public-share", token, run] : ["public-share", token]),
} as const;
