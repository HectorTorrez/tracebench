import { expect, test } from "vitest";
import { parseCsv } from "../csv";
import { casesFrom } from "./import";

test("reads the columns by name, in either language", () => {
  const { cases, skipped } = casesFrom(parseCsv('Título,Mensaje,Contiene,Excluye,Esperado\nReembolso,"Hola, quiero un reembolso",30 días|recibo,gratis,Explica el plazo\nVacía,,a,,\n'));
  expect(skipped).toBe(1);
  expect(cases).toHaveLength(1);
  expect(cases[0]).toMatchObject({ title: "Reembolso", message: "Hola, quiero un reembolso", expect: "Explica el plazo" });
  expect(cases[0]!.checks.map((c) => [c.kind, c.text])).toEqual([["reply_contains", "30 días"], ["reply_contains", "recibo"], ["reply_excludes", "gratis"]]);
});

test("takes a plain list of messages", () => {
  const long = "x".repeat(150);
  const { cases } = casesFrom(parseCsv(`Where is my order?\n${long}`));
  expect(cases.map((c) => c.message)).toEqual(["Where is my order?", long]);
  expect(cases[0]!.checks.map((c) => c.kind)).toEqual(["replies"]);
  expect([...cases[1]!.title]).toHaveLength(100);
  expect(new Set(cases.map((c) => c.id)).size).toBe(2);
});
