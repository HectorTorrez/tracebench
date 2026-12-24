import { expect, test } from "vitest";
import type { Project } from "../api";
import { addSuggested, draftOf, freeName, removeCase, removeParam, removeTool, renameParam, renameTool } from "./draft";

const project: Project = {
  id: "p", name: "Shop", prompt: "",
  tools: [
    { name: "refund", description: "", effect: true, params: [{ name: "amount", type: "number", description: "", required: true }], responses: [
      { when: { amount: "64" }, result: "ok", error: false }, { when: {}, result: "no", error: true },
    ] },
    { name: "lookup", description: "", effect: false, params: [{ name: "amount", type: "string", description: "", required: true }], responses: [{ when: { amount: "1" }, result: "", error: false }] },
  ],
  cases: [
    { id: "a", title: "A", message: "a", expect: "", checks: [{ kind: "called", tool: "refund", args: { amount: "64" } }, { kind: "replies" }, { kind: "called", tool: "lookup", args: { amount: "1" } }] },
    { id: "b", title: "B", message: "b", expect: "", checks: [{ kind: "not_called", tool: "refund" }] },
    { id: "c", title: "C", message: "c", expect: "", checks: [{ kind: "replies" }] },
  ],
};
const draft = () => draftOf(structuredClone(project));
const tool = (d: ReturnType<typeof draft>, name: string) => d.tools.find((t) => t.name === name)!;

test("renaming a tool renames it in its checks, and only there", () => {
  const d = draft();
  const next = renameTool(d, d.tools[0]!.key, "pay_back");
  expect(next.tools.map((t) => t.name)).toEqual(["pay_back", "lookup"]);
  expect(next.cases.map((c) => c.checks.map((k) => k.tool))).toEqual([["pay_back", undefined, "lookup"], ["pay_back"], [undefined]]);
  expect(next.cases[2]).toBe(d.cases[2]); // untouched, so its row isn't drawn again
});

test("renaming a parameter updates the responses and checks of its tool only", () => {
  const d = draft();
  const next = renameParam(d, d.tools[0]!.key, 0, "usd");
  expect(tool(next, "refund").params[0]!.name).toBe("usd");
  expect(tool(next, "refund").responses.map((r) => r.when)).toEqual([{ usd: "64" }, {}]);
  expect(tool(next, "lookup").responses[0]!.when).toEqual({ amount: "1" });
  expect(next.cases[0]!.checks.map((k) => k.args)).toEqual([{ usd: "64" }, undefined, { amount: "1" }]);
});

test("removing a parameter drops its conditions", () => {
  const d = draft();
  const next = removeParam(d, d.tools[0]!.key, 0);
  expect(tool(next, "refund").params).toEqual([]);
  expect(tool(next, "refund").responses.map((r) => r.when)).toEqual([{}, {}]);
  expect(next.cases[0]!.checks.map((k) => k.args)).toEqual([{}, undefined, { amount: "1" }]);
});

test("removing a tool takes its checks, and undo puts both back in their place", () => {
  const d = draft();
  const { draft: next, undo } = removeTool(d, d.tools[0]!.key);
  expect(next.tools.map((t) => t.name)).toEqual(["lookup"]);
  expect(next.cases.map((c) => c.checks.length)).toEqual([2, 0, 1]);
  expect(undo(next)).toEqual(d);
  expect(undo(undo(next))).toEqual(d);
});

test("undo keeps what changed after the removal", () => {
  const d = draft();
  const { draft: next, undo } = removeTool(d, d.tools[0]!.key);
  // Meanwhile another tool took the name and a test went away.
  const later = removeCase(renameTool(next, next.tools[0]!.key, "refund"), "b").draft;
  const back = undo(later);
  expect(back.tools.map((t) => t.name)).toEqual(["refund_2", "refund"]);
  expect(back.cases.map((c) => c.id)).toEqual(["a", "c"]);
  expect(back.cases[0]!.checks.map((k) => k.tool)).toEqual(["refund_2", undefined, "refund"]);
});

test("removing a test and undoing keeps the order", () => {
  const d = draft();
  const { draft: next, undo } = removeCase(d, "b");
  expect(next.cases.map((c) => c.id)).toEqual(["a", "c"]);
  expect(undo(next)).toEqual(d);
  expect(undo({ ...next, cases: [] }).cases.map((c) => c.id)).toEqual(["b"]);
});

test("suggested tests bring their responses, without changing what the others get", () => {
  const d = draft();
  const suggested = (amount: string, result: string) => ({
    case: { id: "suggested-1", title: "New", message: "n", expect: "", checks: [{ kind: "replies" as const }] },
    responses: [{ tool: "refund", when: { amount }, result, error: false }], why: "",
  });
  const next = addSuggested(d, [suggested("90", "new"), suggested("64", "other"), suggested("90", "late")]);
  // Before the one that answers anything, and the ones there stay as they were.
  expect(tool(next, "refund").responses.map((r) => [r.when, r.result])).toEqual([[{ amount: "64" }, "ok"], [{ amount: "90" }, "new"], [{}, "no"]]);
  expect(tool(next, "lookup")).toBe(tool(d, "lookup"));
  expect(new Set(next.cases.map((c) => c.id)).size).toBe(6);
});

test("a free name skips the ones in use", () => {
  expect(freeName("param", ["param", "param_2"])).toBe("param_3");
});
