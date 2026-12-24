import type { Case, CheckDef, Param, Project, Response, Suggestion, Tool } from "../api";

// Tools, parameters, responses and checks have no id of their own, so React gets one here.
export type Keyed<T> = T & { key: string };
export type ToolDraft = Keyed<Omit<Tool, "params" | "responses">> & { params: Keyed<Param>[]; responses: Keyed<Response>[] };
export type CaseDraft = Omit<Case, "checks"> & { checks: Keyed<CheckDef>[] };
export type Draft = Omit<Project, "tools" | "cases"> & { tools: ToolDraft[]; cases: CaseDraft[] };
/** Changes the draft being edited. */
export type Edit = (change: (d: Draft) => Draft) => void;

let keys = 0;
export const keyed = <T,>(v: T): Keyed<T> => ({ ...v, key: `k${++keys}` });
export const draftOf = (p: Project): Draft => ({
  ...p,
  tools: p.tools.map((t) => ({ ...keyed(t), params: t.params.map(keyed), responses: t.responses.map(keyed) })),
  cases: p.cases.map((c) => ({ ...c, checks: c.checks.map(keyed) })),
});

export const newCase = (): CaseDraft => ({
  id: `c${Date.now().toString(36)}${++keys}`, title: "", message: "", expect: "", checks: [keyed<CheckDef>({ kind: "replies" })],
});
export const newTool = (name: string): ToolDraft => ({
  ...keyed({ name, description: "", effect: false }), params: [], responses: [keyed<Response>({ when: {}, result: '{"ok": true}', error: false })],
});

export const at = <T,>(list: T[], i: number, change: Partial<NoInfer<T>>) => list.map((v, j) => (j === i ? { ...v, ...change } : v));
export const without = <T,>(list: T[], i: number) => list.filter((_, j) => j !== i);
const insert = <T,>(list: T[], i: number, v: T) => [...list.slice(0, i), v, ...list.slice(i)];
export const freeName = (base: string, taken: string[]) => {
  let name = base;
  for (let n = 2; taken.includes(name); n++) name = `${base}_${n}`;
  return name;
};

function renameKey(values: Record<string, string>, from: string, to: string) {
  const { [from]: value, ...rest } = values;
  return value === undefined ? values : { ...rest, [to]: value };
}
const mapToolChecks = (cases: CaseDraft[], tool: string, fn: (c: Keyed<CheckDef>) => Keyed<CheckDef>) =>
  cases.map((c) => (c.checks.some((k) => k.tool === tool) ? { ...c, checks: c.checks.map((k) => (k.tool === tool ? fn(k) : k)) } : c));

export const editCase = (d: Draft, id: string, change: Partial<CaseDraft>): Draft =>
  ({ ...d, cases: d.cases.map((c) => (c.id === id ? { ...c, ...change } : c)) });
export const editTool = (d: Draft, key: string, change: Partial<ToolDraft>): Draft =>
  ({ ...d, tools: d.tools.map((t) => (t.key === key ? { ...t, ...change } : t)) });

/** Each removal comes with what puts it back, even if the draft changed in between. */
type Removal = { draft: Draft; undo: (d: Draft) => Draft };

/** Puts a copy of a test right after it. */
export function copyCase(d: Draft, id: string, copy: CaseDraft): Draft {
  const i = d.cases.findIndex((c) => c.id === id);
  return i < 0 ? d : { ...d, cases: insert(d.cases, i + 1, copy) };
}

/**
 * Adds suggested tests with the mock responses they need. The first response that matches
 * answers, so a new one goes before any that would answer for it, and never replaces one.
 */
export function addSuggested(d: Draft, list: Suggestion[]): Draft {
  const covers = (general: Response, r: Response) => Object.entries(general.when).every(([k, v]) => v.trim() === "" || r.when[k] === v);
  let tools = d.tools;
  for (const { tool, ...response } of list.flatMap((s) => s.responses)) {
    tools = tools.map((t) => {
      if (t.name !== tool || t.responses.some((old) => covers(old, response) && covers(response, old))) return t;
      const i = t.responses.findIndex((old) => covers(old, response));
      return { ...t, responses: insert(t.responses, i < 0 ? t.responses.length : i, keyed(response)) };
    });
  }
  return { ...d, tools, cases: [...d.cases, ...list.map((s) => ({ ...s.case, id: newCase().id, checks: s.case.checks.map(keyed) }))] };
}

export function removeCase(d: Draft, id: string): Removal {
  const i = d.cases.findIndex((c) => c.id === id);
  const removed = d.cases[i];
  if (!removed) return { draft: d, undo: (now) => now };
  return {
    draft: { ...d, cases: without(d.cases, i) },
    undo: (now) => (now.cases.some((c) => c.id === id) ? now : { ...now, cases: insert(now.cases, i, removed) }),
  };
}

/** The checks that use the tool go with it, and come back with it. */
export function removeTool(d: Draft, key: string): Removal {
  const i = d.tools.findIndex((t) => t.key === key);
  const removed = d.tools[i];
  if (!removed) return { draft: d, undo: (now) => now };
  const lost = d.cases.flatMap((c) => c.checks.flatMap((check, at) => (check.tool === removed.name || check.before === removed.name ? [{ id: c.id, at, check }] : [])));
  return {
    draft: {
      ...d,
      tools: without(d.tools, i),
      cases: d.cases.map((c) => (c.checks.some((k) => k.tool === removed.name || k.before === removed.name)
        ? { ...c, checks: c.checks.filter((k) => k.tool !== removed.name && k.before !== removed.name) }
        : c)),
    },
    undo: (now) => {
      if (now.tools.some((t) => t.key === key)) return now;
      const name = freeName(removed.name, now.tools.map((t) => t.name));
      return {
        ...now,
        tools: insert(now.tools, i, { ...removed, name }),
        cases: now.cases.map((c) => {
          const mine = lost.filter((l) => l.id === c.id);
          return mine.length === 0 ? c : {
            ...c,
            checks: mine.reduce((list, l) => insert(list, l.at, {
              ...l.check,
              tool: l.check.tool === removed.name ? name : l.check.tool,
              before: l.check.before === removed.name ? name : l.check.before,
            }), c.checks),
          };
        }),
      };
    },
  };
}

export function renameTool(d: Draft, key: string, name: string): Draft {
  const old = d.tools.find((t) => t.key === key);
  if (!old) return d;
  return {
    ...editTool(d, key, { name }),
    cases: d.cases.map((c) => (c.checks.some((k) => k.tool === old.name || k.before === old.name)
      ? {
        ...c,
        checks: c.checks.map((k) => ({
          ...k,
          tool: k.tool === old.name ? name : k.tool,
          before: k.before === old.name ? name : k.before,
        })),
      }
      : c)),
  };
}

export function renameParam(d: Draft, key: string, j: number, name: string): Draft {
  const tool = d.tools.find((t) => t.key === key);
  const old = tool?.params[j]?.name;
  if (!tool || old === undefined) return d;
  return {
    ...editTool(d, key, {
      params: at(tool.params, j, { name }),
      responses: tool.responses.map((r) => ({ ...r, when: renameKey(r.when, old, name) })),
    }),
    cases: mapToolChecks(d.cases, tool.name, (k) => ({ ...k, args: renameKey(k.args ?? {}, old, name) })),
  };
}

export function removeParam(d: Draft, key: string, j: number): Draft {
  const tool = d.tools.find((t) => t.key === key);
  const name = tool?.params[j]?.name;
  if (!tool || name === undefined) return d;
  const drop = (values: Record<string, string>) => Object.fromEntries(Object.entries(values).filter(([k]) => k !== name));
  return {
    ...editTool(d, key, { params: without(tool.params, j), responses: tool.responses.map((r) => ({ ...r, when: drop(r.when) })) }),
    cases: mapToolChecks(d.cases, tool.name, (k) => ({ ...k, args: drop(k.args ?? {}) })),
  };
}

/** What a check needs to know about the tools. */
export type ToolNames = { name: string; params: string[] }[];
export const toolNames = (tools: Pick<Tool, "name" | "params">[]): ToolNames => tools.map((t) => ({ name: t.name, params: t.params.map((p) => p.name) }));
