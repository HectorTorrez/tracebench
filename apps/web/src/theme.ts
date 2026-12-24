import { useSyncExternalStore } from "react";

export type Theme = "system" | "light" | "dark";

const read = (): Theme => {
  const t = localStorage.getItem("theme");
  return t === "light" || t === "dark" ? t : "system";
};

/** public/theme.js applies it to the page. */
export function setTheme(to: Theme) {
  if (to === "system") localStorage.removeItem("theme");
  else localStorage.setItem("theme", to);
  dispatchEvent(new Event("tracebench:theme"));
}

const events = ["storage", "tracebench:theme"];
export const useTheme = () => useSyncExternalStore((changed) => {
  events.forEach((e) => addEventListener(e, changed));
  return () => events.forEach((e) => removeEventListener(e, changed));
}, read);
