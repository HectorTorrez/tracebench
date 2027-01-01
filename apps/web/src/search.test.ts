import { expect, test } from "vitest";
import { parseSearch, stringifySearch } from "./search";

test("what someone searches for stays as text, even if it looks like a number", () => {
  for (const q of ["18557544", "12345678901234567890", "007", "1e5", "true", "null", '"quoted"', "a b&c=d+e", "ñ"]) {
    expect(parseSearch(stringifySearch({ q }))).toEqual({ q });
  }
  expect(parseSearch("?q=18557544")).toEqual({ q: "18557544" });
});

test("empty filters leave no trace in the address", () => {
  expect(stringifySearch({ q: undefined })).toBe("");
  expect(stringifySearch({ create: true })).toBe("?create=true");
});
