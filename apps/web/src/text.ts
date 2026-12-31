export const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

export function matches(text: string, search: string) {
  const at = plain(text);
  return plain(search).split(/\s+/).every((word) => at.includes(word));
}
