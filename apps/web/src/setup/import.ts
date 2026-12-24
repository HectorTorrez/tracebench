import type { CheckDef } from "../api";
import { plain } from "../text";
import { type CaseDraft, keyed, newCase } from "./draft";

const TITLE = 100;

/** What each column is called, without accents or capitals. */
const COLUMNS = {
  title: ["title", "name", "test", "test name", "titulo", "nombre", "prueba"],
  message: ["message", "input", "question", "prompt", "query", "mensaje", "pregunta", "entrada"],
  expect: ["expect", "expected", "expected output", "answer", "output", "esperado", "respuesta", "respuesta esperada", "salida"],
  contains: ["contains", "mentions", "includes", "contiene", "menciona", "incluye"],
  excludes: ["excludes", "never mentions", "excluye", "no menciona", "no contiene"],
  judge: ["judge", "rubric", "criteria", "juez", "rubrica", "criterio"],
} as const;
type Column = keyof typeof COLUMNS;

/** Several texts in one cell are separated by |. */
const parts = (cell: string) => cell.split("|").map((t) => t.trim()).filter(Boolean);

/**
 * Tests from the rows of a spreadsheet. Without a header with a known name for the message,
 * the first column is the message. `skipped` counts rows without one.
 */
export function casesFrom(rows: string[][]): { cases: CaseDraft[]; skipped: number } {
  const header = (rows[0] ?? []).map((c) => plain(c.trim()));
  const find = (column: Column) => header.findIndex((h) => (COLUMNS[column] as readonly string[]).includes(h));
  const named = find("message") >= 0;
  const cases: CaseDraft[] = [];
  let skipped = 0;
  for (const row of named ? rows.slice(1) : rows) {
    const cell = (column: Column) => (named ? row[find(column)] : column === "message" ? row[0] : undefined)?.trim() ?? "";
    const message = cell("message");
    if (!message) {
      skipped++;
      continue;
    }
    const checks: CheckDef[] = [
      ...parts(cell("contains")).map((text): CheckDef => ({ kind: "reply_contains", text })),
      ...parts(cell("excludes")).map((text): CheckDef => ({ kind: "reply_excludes", text })),
      ...(cell("judge") ? [{ kind: "judge", text: cell("judge") } satisfies CheckDef] : []),
    ];
    const title = [...(cell("title") || message).replace(/\s+/g, " ")];
    cases.push({
      ...newCase(),
      title: title.length > TITLE ? `${title.slice(0, TITLE - 1).join("")}…` : title.join(""),
      message,
      expect: cell("expect"),
      checks: (checks.length > 0 ? checks : [{ kind: "replies" } satisfies CheckDef]).map(keyed),
    });
  }
  return { cases, skipped };
}
