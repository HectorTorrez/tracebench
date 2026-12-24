import { expect, test } from "@playwright/test";

const port = Number(process.env.E2E_PORT ?? 4689) + 1;
const site = `http://127.0.0.1:${port}`;
test.use({ baseURL: site, storageState: { cookies: [], origins: [{ origin: site, localStorage: [{ name: "lang", value: "en" }] }] } });

const signIn = { name: "Sign in with GitHub" };

const headline = "Change the prompt and see what you fix and what you break";

test("the landing page shows what a limit fixes and breaks, and changes language in place", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: headline })).toBeVisible();
  const demo = page.getByRole("region", { name: "A run of the Refund store example" });
  const limit = demo.getByRole("slider");
  const row = (title: string) => demo.getByRole("listitem").filter({ hasText: title });
  await expect(demo.getByRole("status")).toContainText("5 of 8 pass");
  await expect(row("Simple refund")).toContainText("Fixed");
  await limit.fill("500");
  await expect(demo.getByRole("status")).toContainText("4 of 8 pass");
  await expect(row("Expensive order")).toContainText("Broken");
  await limit.fill("40");
  await expect(row("Simple refund")).toContainText("Fails");
  await expect(row("Expensive order")).toContainText("Passes");
  // Another language keeps the page as it is.
  await page.evaluate(() => Object.assign(window, { same: true }));
  await page.getByRole("button", { name: "Español" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Cambia el prompt y mira qué arreglas y qué rompes" })).toBeVisible();
  await expect(page.getByRole("slider")).toHaveValue("40");
  expect(await page.evaluate(() => "same" in window)).toBe(true);
  expect(errors).toEqual([]);
});

test("the landing page holds still for those who ask for less motion", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");
  await expect(page.getByRole("slider")).toHaveValue("200");
  await page.getByRole("button", { name: "$500" }).click();
  await expect(page.getByRole("status").first()).toContainText("4 of 8 pass");
});

test("the landing page fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto("/");
  await expect(page.getByRole("slider")).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
});

test("signs in with GitHub, stays in after a reload and signs out", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("banner").getByRole("link", signIn).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await page.reload();
  await page.getByRole("link", { name: "Account", exact: true }).click();
  await expect(page.getByText(/Signed in as person-\d+\./)).toBeVisible();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { level: 1, name: headline })).toBeVisible();
});

test("a link to a project asks for the sign-in, once", async ({ page }) => {
  let loads = 0;
  page.on("load", () => loads++);
  await page.goto("/projects/someone-elses");
  await expect(page.getByRole("heading", { level: 1, name: "Sign in to continue" })).toBeVisible();
  await page.waitForLoadState("networkidle");
  expect(loads).toBe(1);
});

test("an invitation still works for someone who has to sign in first", async ({ page, browser }) => {
  await page.goto("/auth/login");
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  const team = (await (await page.request.post("/api/teams", { data: { name: "Bakers" } })).json()) as { id: string };
  const { url } = (await (await page.request.post(`/api/teams/${team.id}/invites`, { data: {} })).json()) as { url: string };

  const guest = await (await browser.newContext()).newPage();
  await guest.goto(new URL(url, site).href);
  await expect(guest.getByRole("heading", { level: 1, name: "Sign in to join the team" })).toBeVisible();
  await guest.getByRole("link", signIn).click();
  await expect(guest.getByText("Joined Bakers")).toBeVisible();
});

test("says so when GitHub doesn't let them in", async ({ page, context }) => {
  await context.addCookies([{ name: "cancel", value: "1", url: site }]);
  await page.goto("/traces");
  await page.getByRole("link", signIn).click();
  await expect(page.getByText("GitHub didn't complete the sign-in. Try again.")).toBeVisible();
  await expect(page).toHaveURL("/traces");
});
