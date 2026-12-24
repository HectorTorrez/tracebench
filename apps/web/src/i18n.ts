import { useSyncExternalStore } from "react";
import { es, esServer, type Text } from "./es";

export type Lang = "es" | "en";

export let lang: Lang = localStorage.getItem("lang") === "en" ? "en" : "es";
function tell() {
  document.documentElement.lang = lang;
  // The server reads it for what it writes itself: the examples and the suggested instructions.
  document.cookie = `lang=${lang}; path=/; max-age=31536000; samesite=lax`;
}
tell();

const listeners = new Set<() => void>();
export function onLang(changed: () => void) {
  listeners.add(changed);
  return () => void listeners.delete(changed);
}
export function setLang(to: Lang) {
  if (to === lang) return;
  localStorage.setItem("lang", to);
  lang = to;
  tell();
  listeners.forEach((changed) => changed());
}
/** Draws the component again, with what is inside it, when the language changes. Pages have
 * it already. Memoized components need their own, and texts can't be constants of a module:
 * those are read only once. */
export const useLang = () => useSyncExternalStore(onLang, () => lang);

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
