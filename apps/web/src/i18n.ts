import { es, esServer, type Text } from "./es";

export type Lang = "es" | "en";

const stored = localStorage.getItem("lang");
export const lang: Lang = stored === "en" ? "en" : "es";
document.documentElement.lang = lang;
// The server reads it for what it writes itself: the examples and the suggested instructions.
document.cookie = `lang=${lang}; path=/; max-age=31536000; samesite=lax`;

/** Texts are read as the page draws, so a new language needs a reload. */
export function setLang(to: Lang) {
  localStorage.setItem("lang", to);
  location.reload();
}

const fill = (text: string, values: (string | number | undefined)[]) => text.replace(/\{(\d)\}/g, (_, i) => String(values[Number(i)] ?? ""));

/** The text in the chosen language. {0}, {1}… are replaced by the values. */
export const tr = (text: Text, ...values: (string | number | undefined)[]) => fill(lang === "es" ? es[text] : text, values);

const NOUNS = {
  test: ["prueba", "pruebas"],
  check: ["comprobación", "comprobaciones"],
  tool: ["herramienta", "herramientas"],
} as const;
export function plural(n: number, noun: keyof typeof NOUNS) {
  if (lang === "es") return `${n} ${NOUNS[noun][n === 1 ? 0 : 1]}`;
  return `${n} ${noun}${n === 1 ? "" : "s"}`;
}

const patterns = Object.entries(esServer).map(([en, text]) => ({
  text,
  re: new RegExp(`^${en.split(/\{\d\}/).map((s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("([\\s\\S]*?)")}$`),
}));

/** Translates a message the server wrote in English. An unknown one stays as it is. */
export function fromServer(message: string): string {
  if (lang === "en") return message;
  for (const { re, text } of patterns) {
    const m = re.exec(message);
    if (m) return fill(text, m.slice(1));
  }
  return message;
}
