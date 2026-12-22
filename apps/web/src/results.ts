import { type Bench, type CaseStats, cost, modelOf, ms, passed, type TraceSummary, type Version } from "./api";

export type Outcome = "broke" | "fixed" | "failing" | "passing" | "unknown";

/** What happened to a test between two versions. */
export function outcome(before?: TraceSummary, now?: TraceSummary): Outcome {
  if (!before || !now) return "unknown";
  // With another model, case or tools, the prompt may not be what made the difference.
  if (modelOf(now) !== modelOf(before) || now.setupKey !== before.setupKey) return "unknown";
  if (passed(now)) return passed(before) ? "passing" : "fixed";
  return passed(before) ? "broke" : "failing";
}

/** A case is unstable when some attempts passed and others failed. */
export const isUnstable = (s?: CaseStats) => !!s && s.passed > 0 && s.passed < s.total;

/** How many times each test ran in a version (1 when not repeated). */
export const repeatsOf = (v: Version) => Math.max(1, ...Object.values(v.stats ?? {}).map((s) => s.total));

/** The results of a version that still match the project's current cases and tools. */
export const current = (bench: Bench, v: Version) =>
  bench.project.cases.flatMap((c) => {
    const t = v.results[c.id];
    return t && t.setupKey === bench.keys[c.id] ? [t] : [];
  });

export const score = (bench: Bench, v: Version) => current(bench, v).filter(passed).length;

/** The current tests in a version that passed some attempts and failed others. */
export const unstable = (bench: Bench, v: Version) => current(bench, v).filter((t) => isUnstable(v.stats?.[t.caseId!]));

/** Score, cost and average duration per attempt across the current tests of a version. */
export function versionTotals(bench: Bench, v: Version) {
  const ran = current(bench, v);
  const items = ran.map((t) => v.stats?.[t.caseId!] ?? { durationMs: t.durationMs, total: 1, costUsd: t.costUsd, costUnknown: t.costUnknown });
  const attempts = items.reduce((n, s) => n + s.total, 0);
  return {
    ran: ran.length,
    score: ran.filter(passed).length,
    cost: cost(items),
    time: attempts > 0 ? ms(items.reduce((n, s) => n + s.durationMs, 0) / attempts) : "–",
  };
}

/** The tests a version fixed and broke, leaving out results that are outdated. */
export function changes(bench: Bench, v: Version, prev?: Version) {
  const ran = current(bench, v);
  const of = (kind: Outcome) => ran.filter((t) => outcome(prev?.results[t.caseId!], t) === kind);
  return { broke: of("broke"), fixed: of("fixed"), failing: of("failing") };
}
