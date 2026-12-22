export type Part = { kind: "same" | "del" | "add"; text: string };
export type Line = { kind: Part["kind"]; parts: Part[] };

/** The shortest way from one list to the other, by longest common subsequence. */
export function diff(from: string[], to: string[]): Part[] {
  let start = 0;
  while (start < from.length && start < to.length && from[start] === to[start]) start++;
  let end = 0;
  while (end < from.length - start && end < to.length - start && from[from.length - 1 - end] === to[to.length - 1 - end]) end++;
  const a = from.slice(start, from.length - end);
  const b = to.slice(start, to.length - end);
  const part = (kind: Part["kind"]) => (text: string): Part => ({ kind, text });
  const around = (middle: Part[]) => [...from.slice(0, start).map(part("same")), ...middle, ...from.slice(from.length - end).map(part("same"))];
  // The table would be too large to be worth it.
  if (a.length * b.length > 1_000_000) return around([...a.map(part("del")), ...b.map(part("add"))]);

  // common[i][j] is how much a from i and b from j have in common.
  const common = Array.from({ length: a.length + 1 }, () => new Uint16Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      common[i]![j] = a[i] === b[j] ? common[i + 1]![j + 1]! + 1 : Math.max(common[i + 1]![j]!, common[i]![j + 1]!);
    }
  }
  const middle: Part[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      middle.push({ kind: "same", text: a[i++]! });
      j++;
    } else if (j >= b.length || (i < a.length && common[i + 1]![j]! >= common[i]![j + 1]!)) middle.push({ kind: "del", text: a[i++]! });
    else middle.push({ kind: "add", text: b[j++]! });
  }
  return around(middle);
}

const lines = (text: string) => (text === "" ? [] : text.split("\n"));
const words = (line: string) => line.match(/\s+|[^\s]+/g) ?? [];

/** The lines two texts share and the ones that changed, with the words that differ in each. */
export function diffLines(from: string, to: string): Line[] {
  const parts = diff(lines(from), lines(to));
  const out: Line[] = [];
  for (let i = 0; i < parts.length;) {
    if (parts[i]!.kind === "same") {
      out.push({ kind: "same", parts: [parts[i++]!] });
      continue;
    }
    const block: Part[] = [];
    while (i < parts.length && parts[i]!.kind !== "same") block.push(parts[i++]!);
    const gone = block.filter((p) => p.kind === "del");
    const added = block.filter((p) => p.kind === "add");
    // A line that was edited appears as one removed and one added: mark what changed inside.
    const pairs = gone.map((g, k) => {
      const other = added[k];
      if (!other) return null;
      const inside = diff(words(g.text), words(other.text));
      const shared = inside.filter((p) => p.kind === "same" && p.text.trim()).length;
      return shared > 0 && shared * 3 >= Math.min(words(g.text).length, words(other.text).length) / 2 ? inside : null;
    });
    gone.forEach((g, k) => out.push({ kind: "del", parts: pairs[k]?.filter((p) => p.kind !== "add") ?? [{ kind: "same", text: g.text }] }));
    added.forEach((a, k) => out.push({ kind: "add", parts: pairs[k]?.filter((p) => p.kind !== "del") ?? [{ kind: "same", text: a.text }] }));
  }
  return out;
}
