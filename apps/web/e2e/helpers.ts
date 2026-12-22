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
