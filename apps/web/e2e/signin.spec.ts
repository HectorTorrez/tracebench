import { expect, test } from "@playwright/test";

const port = Number(process.env.E2E_PORT ?? 4689) + 1;
const site = `http://127.0.0.1:${port}`;
test.use({ baseURL: site, storageState: { cookies: [], origins: [{ origin: site, localStorage: [{ name: "lang", value: "en" }] }] } });

const signIn = { name: "Sign in with GitHub" };

test("the landing page shows what each version of the prompt does", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: "Find the step where your agent went wrong" })).toBeVisible();
  await expect(page.getByText("4 of 8 tests pass")).toBeVisible();
  await page.getByRole("button", { name: "v3" }).click();
  await expect(page.getByText("5 of 8 tests pass")).toBeVisible();
  await page.getByRole("button", { name: "Español" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Encuentra el paso en el que falló tu agente" })).toBeVisible();
});

test("signs in with GitHub, stays in after a reload and signs out", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("banner").getByRole("link", signIn).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await page.reload();
  await page.getByRole("link", { name: "Account", exact: true }).click();
  await expect(page.getByText(/Signed in as person-\d+\./)).toBeVisible();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Find the step where your agent went wrong" })).toBeVisible();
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
