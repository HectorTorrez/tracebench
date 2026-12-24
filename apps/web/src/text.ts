/** To search without minding capitals or accents. */
export const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

/** Whether a text has every word of a search, in any order. */
export function matches(text: string, search: string) {
  const at = plain(text);
  return plain(search).split(/\s+/).every((word) => at.includes(word));
}
