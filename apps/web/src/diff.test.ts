import { expect, test } from "vitest";
import { diffLines } from "./diff";

const show = (from: string, to: string) => diffLines(from, to).map((l) => ({ same: " ", del: "-", add: "+" })[l.kind] + l.parts.map((p) => (p.kind === "same" ? p.text : `[${p.text}]`)).join(""));

test("keeps shared lines and marks added and removed ones", () => {
  expect(show("a\nb\nc", "a\nc\nd")).toEqual([" a", "-b", " c", "+d"]);
  expect(show("a\nb", "a\nb")).toEqual([" a", " b"]);
  expect(show("", "a")).toEqual(["+a"]);
});

test("marks the words that changed in an edited line", () => {
  expect(show("Refund orders within 30 days.", "Refund orders within 60 days.")).toEqual(["-Refund orders within [30] days.", "+Refund orders within [60] days."]);
});

test("lines with little in common are shown whole", () => {
  expect(show("Be kind.", "Never refund an order twice.")).toEqual(["-Be kind.", "+Never refund an order twice."]);
});

test("each side can be rebuilt from the difference, also when it is very long", () => {
  const from = Array.from({ length: 1500 }, (_, i) => `line ${i % 7} ${i}`).join("\n");
  const to = Array.from({ length: 1500 }, (_, i) => `line ${i % 5} ${i}`).join("\n");
  const lines = diffLines(from, to);
  const side = (skip: string) => lines.filter((l) => l.kind !== skip).map((l) => l.parts.map((p) => p.text).join("")).join("\n");
  expect(side("add")).toBe(from);
  expect(side("del")).toBe(to);
});
