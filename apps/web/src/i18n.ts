import { useSyncExternalStore } from "react";
import { es, esServer, type Text } from "./es";

export type Lang = "es" | "en";

const isLang = (value: string | null | undefined): value is Lang => value === "es" || value === "en";

function preferredLang(): Lang {
  const chosen = localStorage.getItem("lang");
  if (isLang(chosen)) return chosen;
  return navigator.languages.map((tag) => tag.toLowerCase().split("-")[0]).find(isLang) ?? "en";
}

export let lang: Lang = preferredLang();
function tell() {
  document.documentElement.lang = lang;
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
export const useLang = () => useSyncExternalStore(onLang, () => lang);

const fill = (text: string, values: (string | number | undefined)[]) => text.replace(/\{(\d)\}/g, (_, i) => String(values[Number(i)] ?? ""));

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

export function fromServer(message: string): string {
  if (lang === "en") return message;
  for (const { re, text } of patterns) {
    const m = re.exec(message);
    if (m) return fill(text, m.slice(1));
  }
  return message;
}
