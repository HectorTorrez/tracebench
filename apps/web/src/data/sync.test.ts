import { QueryClient, type QueryKey, QueryObserver } from "@tanstack/react-query";
import { beforeEach, expect, test } from "vitest";
import type { Config } from "../api";
import { keys } from "./keys";
import { forget, isActiveTeam, sync } from "./sync";

const all: Record<string, QueryKey> = {
  config: keys.config,
  teams: keys.teams,
  tokens: keys.tokens,
  shares: keys.shares,
  link: keys.publicShare("s1"),
  linkRun: keys.publicShare("s1", "t1"),
  projects: keys.projects.list,
  p1: keys.projects.detail("p1"),
  p2: keys.projects.detail("p2"),
  pages: keys.traces.page({ source: "otlp" }),
  found: keys.traces.found("shop"),
  t1: keys.traces.detail("t1"),
  t2: keys.traces.detail("t2"),
  draft1: keys.traces.draft("t1"),
};
let client: QueryClient;
beforeEach(() => {
  client = new QueryClient();
  for (const key of Object.values(all)) client.setQueryData(key, []);
});
const names = (is: (key: QueryKey) => boolean) => Object.keys(all).filter((name) => is(all[name]!));
const old = () => names((key) => client.getQueryState(key)?.isInvalidated === true);
const gone = () => names((key) => client.getQueryState(key) === undefined);

test("each write refreshes what it changed and nothing else", async () => {
  const cases: [() => Promise<unknown>, string[]][] = [
    [() => sync.projectAdded(client), ["projects", "pages", "found"]],
    [() => sync.projectSaved(client, "p1"), ["shares", "projects", "p1"]],
    [() => sync.testsRan(client, "p1"), ["projects", "p1", "pages", "found"]],
    [() => sync.projectReset(client, "p1"), ["shares", "projects", "p1", "pages", "found", "t1", "t2", "draft1"]],
    [() => sync.accountChanged(client), ["config", "teams"]],
  ];
  for (const [write, expected] of cases) {
    for (const key of Object.values(all)) client.setQueryData(key, []);
    await write();
    expect(old()).toEqual(expected);
    expect(gone()).toEqual([]);
  }
});

test("what was deleted leaves the cache", async () => {
  await sync.tracesDeleted(client, ["t1"]);
  expect(gone()).toEqual(["t1", "draft1"]);
  expect(old()).toEqual(["shares", "p1", "p2", "pages", "found"]);
  await sync.projectDeleted(client, "p1");
  expect(gone()).toEqual(["p1", "t1", "draft1"]);
  await sync.shareRevoked(client, "s1");
  expect(gone()).toEqual(["link", "linkRun", "p1", "t1", "draft1"]);
});

test("another workspace never shows the data of the one before", async () => {
  // One is on screen, and the server is slow to answer for the new workspace.
  let answer = (_: string[]) => {};
  const open = new QueryObserver<string[]>(client, { queryKey: all.p1!, queryFn: () => new Promise((resolve) => (answer = resolve)), staleTime: Infinity });
  const close = open.subscribe(() => {});
  expect(open.getCurrentResult().data).toEqual([]);
  const switched = sync.workspaceSwitched(client);
  await expect.poll(() => open.getCurrentResult().isPending).toBe(true);
  expect(names((key) => client.getQueryData(key) !== undefined)).toEqual(["config", "teams"]);
  answer(["new"]);
  await switched;
  expect(open.getCurrentResult().data).toEqual(["new"]);
  close();
});

test("deleted things leave the lists before they refresh", () => {
  client.setQueryData(all.projects!, [{ id: "p1" }, { id: "p2" }]);
  forget.project(client, "p1");
  expect(client.getQueryData(all.projects!)).toEqual([{ id: "p2" }]);
  client.setQueryData(all.pages!, { pages: [[{ id: "t1" }, { id: "t2" }], [{ id: "t3" }]], pageParams: [undefined, 5] });
  forget.traces(client, ["t1", "t3"]);
  expect(client.getQueryData(all.pages!)).toEqual({ pages: [[{ id: "t2" }], []], pageParams: [undefined, 5] });
  expect(client.getQueryData(all.found!)).toEqual([]); // not in pages, so left alone
});

test("knows which team is active", () => {
  client.setQueryData(keys.config, { activeTeam: { id: "a" } } as Config);
  expect([isActiveTeam(client, "a"), isActiveTeam(client, "b")]).toEqual([true, false]);
});
