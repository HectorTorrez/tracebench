import { type APIRequestContext, expect, type Page } from "@playwright/test";
import type { Bench, Project } from "../src/api";

/** A copy of the refund example, so that tests don't share data. It has 8 tests and 2 versions. */
export async function copyExample(request: APIRequestContext, name = "Shop copy") {
  const res = await request.post("/api/projects", { data: { name, example: "refunds" } });
  expect(res.ok()).toBe(true);
  return (await res.json()) as Project;
}

export async function bench(request: APIRequestContext, id: string) {
  return (await (await request.get(`/api/projects/${id}`)).json()) as Bench;
}

/** Coming back to the browser tab is what makes the page refresh its data. */
export async function comeBack(page: Page) {
  await page.waitForTimeout(5_100); // data younger than this isn't refreshed
  await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
}

/** Follows a link of the menu, which keeps the page alive. */
export const menu = (page: Page, name: string) => page.getByRole("navigation", { name: "Main" }).getByRole("link", { name }).click();
export const tab = (page: Page, name: string) => page.getByRole("navigation", { name: "Project", exact: true }).getByRole("link", { name }).click();
/** The bar at the bottom of the settings. */
export const saved = (page: Page) => expect(page.getByRole("status").filter({ hasText: "Saved." })).toBeVisible();

/** A run as an OpenTelemetry exporter sends it: the tool fails and nobody answers. */
export async function sendTrace(request: APIRequestContext, name = "weather-agent") {
  const traceId = crypto.randomUUID().replaceAll("-", "");
  const at = (ms: number) => String(BigInt(Date.now() + ms) * 1_000_000n);
  const attributes = (values: Record<string, string>) => Object.entries(values).map(([key, stringValue]) => ({ key, value: { stringValue } }));
  const root = "a000000000000001";
  const res = await request.post("/v1/traces", { data: { resourceSpans: [{ scopeSpans: [{ spans: [
    { traceId, spanId: root, name, startTimeUnixNano: at(0), endTimeUnixNano: at(900), attributes: attributes({ "gen_ai.operation.name": "invoke_agent" }) },
    { traceId, spanId: "a000000000000002", parentSpanId: root, name: "chat", startTimeUnixNano: at(10), endTimeUnixNano: at(400),
      attributes: attributes({ "gen_ai.operation.name": "chat", "gen_ai.input.messages": JSON.stringify([{ role: "user", content: "Will it rain in Lima?" }]) }) },
    { traceId, spanId: "a000000000000003", parentSpanId: root, name: "get_forecast", startTimeUnixNano: at(410), endTimeUnixNano: at(890), status: { code: 2, message: "timed out" },
      attributes: attributes({ "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "get_forecast", "gen_ai.tool.call.arguments": '{"city":"Lima"}' }) },
  ] }] }] } });
  expect(res.ok()).toBe(true);
  return traceId;
}
