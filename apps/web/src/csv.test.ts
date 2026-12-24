import { expect, test } from "vitest";
import { fileName, parseCsv, toCsv } from "./csv";

test("quotes keep commas, line breaks and other quotes", () => {
  expect(parseCsv('title,message\r\n"Refund, late","Hi\nI want ""my"" money"\n\n')).toEqual([["title", "message"], ["Refund, late", 'Hi\nI want "my" money']]);
});

test("tabs and semicolons work too, as spreadsheets use them", () => {
  expect(parseCsv("title\tmessage\nA, b\tHi")).toEqual([["title", "message"], ["A, b", "Hi"]]);
  expect(parseCsv("\uFEFFtitle;message\nA;Hi, there")).toEqual([["title", "message"], ["A", "Hi, there"]]);
  expect(parseCsv("")).toEqual([]);
});

test("what is written reads back the same, and formulas don't run", () => {
  const rows = [["a,b", 'say "hi"'], ["line\nbreak", "plain"]];
  expect(parseCsv(toCsv(rows))).toEqual(rows);
  expect(toCsv([["=1+1", -2]])).toBe("'=1+1,-2");
});

test("file names are safe", () => {
  expect(fileName("Atención / Perú", "json")).toBe("atencion-peru.json");
  expect(fileName("日本", "csv")).toBe("project.csv");
});
