import { expect, test, vi } from "vitest";
import type { Bench, CaseStats, TraceSummary, Version } from "./api";

// The language is read when the module loads.
vi.stubGlobal("localStorage", { getItem: () => "en" });
vi.stubGlobal("document", { documentElement: {} });
const { compareOutcome, isUnstable, outcome, repeatsOf, unstable, versionTotals } = await import("./results");

const run = (pass: boolean, more: Partial<TraceSummary> = {}) => ({ checks: [{ label: "", pass, got: "" }], setupKey: "k", model: "m", durationMs: 100, costUsd: 0.01, ...more }) as TraceSummary;
const stat = (passed: number, total: number, more: Partial<CaseStats> = {}): CaseStats => ({
  passed, total, durationMs: total * 100, tokensIn: total * 10, tokensOut: total * 5, costUsd: total * 0.01, ...more,
});

test("says what a version did to a test", () => {
  expect(outcome(run(true), run(false))).toBe("broke");
  expect(outcome(run(false), run(true))).toBe("fixed");
  expect(outcome(run(false), run(false))).toBe("failing");
  expect(outcome(run(true), run(true))).toBe("passing");
});

test("doesn't blame the prompt when something else changed", () => {
  expect(outcome(undefined, run(true))).toBe("unknown");
  expect(outcome(run(false), run(true, { setupKey: "other" }))).toBe("unknown");
  expect(outcome(run(false), run(true, { model: "other" }))).toBe("unknown");
});

test("compareOutcome allows comparing two different models on the same setup", () => {
  expect(compareOutcome(run(false, { model: "m1" }), run(true, { model: "m2" }))).toBe("fixed");
  expect(compareOutcome(run(true, { model: "m1" }), run(false, { model: "m2" }))).toBe("broke");
  expect(compareOutcome(run(false, { model: "m1" }), run(true, { model: "m2", setupKey: "other" }))).toBe("unknown");
});

test("detects unstable cases and repeat counts", () => {
  expect(isUnstable(undefined)).toBe(false);
  expect(isUnstable(stat(5, 5))).toBe(false);
  expect(isUnstable(stat(0, 5))).toBe(false);
  expect(isUnstable(stat(3, 5))).toBe(true);

  const v1 = { id: 1, n: 1, text: "p", createdAt: 0, results: {} } as Version;
  expect(repeatsOf(v1)).toBe(1);
  const v2 = { ...v1, stats: { a: stat(5, 5), b: stat(3, 5) } } as Version;
  expect(repeatsOf(v2)).toBe(5);
});

test("totals and unstable list account for repeated runs and ignore outdated ones", () => {
  const v: Version = {
    id: 1, n: 1, text: "p", createdAt: 0,
    results: {
      a: run(true, { caseId: "a", id: "t1" }),
      b: run(false, { caseId: "b", id: "t2" }),
      c: run(false, { caseId: "c", id: "t3", setupKey: "old" }),
    },
    stats: {
      a: stat(5, 5, { durationMs: 1000, costUsd: 0.05 }),
      b: stat(3, 5, { durationMs: 2000, costUsd: 0.05 }),
      c: stat(2, 5, { durationMs: 500, costUsd: 0.05 }),
    },
  };
  const bench = {
    project: { cases: [{ id: "a" }, { id: "b" }, { id: "c" }] },
    keys: { a: "k", b: "k", c: "k" },
    versions: [v],
  } as unknown as Bench;

  expect(unstable(bench, v).map((t) => t.caseId)).toEqual(["b"]);
  expect(versionTotals(bench, v)).toEqual({
    ran: 2,
    score: 1,
    cost: "$0.1000",
    time: "300 ms",
  });
});
