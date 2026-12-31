import { parseSync } from "vite";
import { expect, test } from "vitest";

const files = import.meta.glob<string>(
  ["../**/*.{ts,tsx,js,mjs,html}", "../../../examples/**/*.{js,mjs,ts}", "!../**/{node_modules,dist,test-results,playwright-report}/**"],
  { query: "?raw", import: "default", eager: true },
);

function comments(path: string, source: string) {
  if (path.endsWith(".html")) return source.match(/<!--[\s\S]*?-->/g) ?? [];
  return parseSync(path, source).comments.map((comment) => comment.value.trim());
}

test("the code has no comments", () => {
  const found = Object.entries(files).flatMap(([path, source]) => comments(path, source).map((text) => `${path}: ${text}`));
  expect(Object.keys(files).length).toBeGreaterThan(50);
  expect(found).toEqual([]);
});
