import { beforeEach, expect, test, vi } from "vitest";
import type { Check, CheckDef, Span, Trace } from "./api";

let advice: typeof import("./advice");
beforeEach(async () => {
  vi.resetModules();
  vi.stubGlobal("localStorage", { getItem: () => "en" });
  vi.stubGlobal("document", { documentElement: {} });
  advice = await import("./advice");
});

const span = (s: Partial<Span>): Span => ({ id: "s", parentId: "", name: "agent", kind: "agent", startMs: 0, endMs: 1, status: "ok", input: "", output: "", tokensIn: 0, tokensOut: 0, costUsd: 0, ...s });
function run(defs: CheckDef[], checks: Partial<Check>[], more: Partial<Trace> = {}): Trace {
  return {
    id: "t", name: "Cancel", source: "demo", model: "agent at localhost:4710", createdAt: 0, durationMs: 1, tokensIn: 0, tokensOut: 0, costUsd: 0, spanCount: 1, status: "ok", promptText: "Be kind.",
    checks: checks.map((c) => ({ label: "", pass: false, got: "", ...c })), spans: [span({})],
    setup: { agentUrl: "http://localhost:4710", tools: [{ name: "cancel", description: "", effect: true, params: [], responses: [] }], case: { id: "c", title: "On its way", message: "Cancel", expect: "Hands it to a person", checks: defs } },
    ...more,
  };
}

test("the failed checks become one rule for the prompt", () => {
  const trace = run([{ kind: "not_called", tool: "cancel" }, { kind: "called", tool: "human" }, { kind: "replies" }], [{ got: "called" }, { got: "not called" }, { pass: true }]);
  const list = advice.adviseTrace(trace);
  expect(list.flatMap((a) => a.rule ?? [])).toEqual(["In cases like “On its way”: don't use cancel; use human. What's right: Hands it to a person"]);
  expect(list.map((a) => a.text).join()).toMatch(/cancel changes something.*toolCalls/);

  const again = advice.adviseTrace({ ...trace, promptText: `Be kind.\n${list[0]!.rule}` });
  expect(again[0]!.text).toMatch(/already says this/);
  expect(again[0]!.rule).toBeUndefined();
});

test("a run that passed, or of the simulated model, has nothing to fix", () => {
  expect(advice.adviseTrace(run([{ kind: "replies" }], [{ pass: true }]))).toEqual([]);
  expect(advice.adviseTrace(run([{ kind: "replies" }], [{}], { model: "sim-1 (simulated)" }))).toEqual([]);
});

test("a run that broke explains the error, not the checks", () => {
  const broke = (output: string) => advice.adviseTrace(run([{ kind: "not_called", tool: "cancel" }], [{ got: output }], { spans: [span({}), span({ id: "r", name: "reply", kind: "other", status: "error", output })] }));
  expect(broke("the agent answered 500: el modelo no contestó: Not logged in")[0]!.code).toContain("claude auth login");
  expect(broke("the agent answered 500: spawn claude ENOENT")[0]!.code).toBe("claude --version");
  expect(broke("the agent answered 500: You've hit your limit")[0]!.text).toMatch(/limit/);
  expect(broke("something new")).toHaveLength(1);
});

test("an agent that can't be reached gets the command to start it", () => {
  const reason = "couldn't reach your agent: check that it is running and its URL is right";
  expect(advice.adviseError(reason)[0]!.code).toContain("agent.mjs");
  expect(advice.adviseError(reason, true).at(-1)!.text).toMatch(/tunnel/);
  expect(advice.adviseError("Codex didn't answer: unknown")[0]!.code).toContain("codex login");
  expect(advice.adviseError("Antigravity CLI didn't answer: quota")[0]!.text).toMatch(/limit/);
  expect(advice.adviseError("Antigravity CLI didn't answer: unknown")[0]!.code).toBe("agy login");
  expect(advice.adviseError("Ollama is not running on this machine")[0]!.code).toBe("ollama serve");
  expect(advice.adviseError("OpenCode didn't answer: unknown")[0]!.code).toContain("opencode auth login");
  expect(advice.adviseError("not found")).toEqual([]);
});

test("a rejected key is replaced by a created one, without making one up", () => {
  const list = advice.adviseError("your agent answered 401: check the key saved for it");
  expect(list[0]!.text).toMatch(/press Create a key/);
  expect(list.every((a) => a.code === undefined)).toBe(true);
});

test("a received trace blames the deepest error", () => {
  const trace = run([], [], { source: "otlp", setup: undefined, status: "error", spans: [span({ status: "error" }), span({ id: "x", parentId: "s", name: "get_forecast", kind: "tool", status: "error", output: "timed out" })] });
  const list = advice.adviseTrace(trace);
  expect(list[0]!.text).toMatch(/^get_forecast returned an error/);
  expect(list.at(-1)!.rule).toMatch(/get_forecast fails/);
});
