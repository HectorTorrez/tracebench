import { beforeEach, expect, test, vi } from "vitest";

/** The language is read once, when the module loads. */
async function load(lang: string) {
  vi.resetModules();
  vi.stubGlobal("localStorage", { getItem: () => lang });
  vi.stubGlobal("document", { documentElement: {} });
  return import("./i18n");
}
let es: Awaited<ReturnType<typeof load>>;
beforeEach(async () => {
  es = await load("es");
});

test("a server message picks the most specific pattern", () => {
  expect(es.fromServer("Calls refund once with amount=64")).toBe("Usa refund una vez con amount=64");
  expect(es.fromServer("Calls refund once")).toBe("Usa refund una vez");
  expect(es.fromServer("Calls refund with amount=64")).toBe("Usa refund con amount=64");
  expect(es.fromServer("Never calls refund")).toBe("Nunca usa refund");
  expect(es.fromServer("your agent answered 401: check the key saved for it")).toBe("tu agente respondió 401: revisa la clave que guardaste");
  expect(es.fromServer("your agent answered 500 instead of 200")).toBe("tu agente respondió 500 en lugar de 200");
});

test("values with symbols, line breaks or braces stay as they are", () => {
  expect(es.fromServer("The reply mentions $64 (a.b)\n{0}")).toBe("La respuesta menciona $64 (a.b)\n{0}");
});

test("an unknown message stays in English", () => {
  expect(es.fromServer("brand new error")).toBe("brand new error");
});

test("English leaves server messages alone", async () => {
  const en = await load("en");
  expect(en.fromServer("not found")).toBe("not found");
  expect(en.plural(1, "test")).toBe("1 test");
  expect(en.tr("Run {0}", en.plural(8, "test"))).toBe("Run 8 tests");
});

test("plurals in Spanish", () => {
  expect([es.plural(1, "check"), es.plural(2, "tool")]).toEqual(["1 comprobación", "2 herramientas"]);
});
