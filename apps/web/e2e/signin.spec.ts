import { expect, test } from "@playwright/test";

const port = Number(process.env.E2E_PORT ?? 4689) + 1;
const site = `http://127.0.0.1:${port}`;
test.use({ baseURL: site, storageState: { cookies: [], origins: [{ origin: site, localStorage: [{ name: "lang", value: "en" }] }] } });

const signIn = { name: "Sign in with GitHub" };

test("the landing page tells the run as it scrolls, and changes language in place", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: "Find the step where your agent went wrong" })).toBeVisible();
  const story = page.getByRole("region", { name: "A run of the Refund store example" });
  await expect(story).toHaveAttribute("data-ready", "true");
  /** A place in the story, from its start to its end. */
  const go = (x: number) => story.evaluate((el, x) => scrollTo(0, (el.clientHeight - innerHeight) * x), x);
  const shown = (text: string) => expect(story.locator('[data-on="true"]', { hasText: text }).first()).toBeAttached();
  await go(0.29);
  await shown("Ana was due $64 and got nothing.");
  await go(0.45);
  await shown("Change one line.");
  await go(0.64);
  await shown("Ana gets her $64 back.");
  await go(0.87);
  await shown("4/8");
  await go(1);
  await shown("5/8");
  // Another language keeps the page as it is.
  await page.evaluate(() => Object.assign(window, { same: true }));
  await page.getByRole("button", { name: "Español" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Encuentra el paso en el que falló tu agente" })).toBeAttached();
  await expect(page.getByText("Con el límite en $200 vuelve a pasar")).toBeAttached();
  expect(await page.evaluate(() => "same" in window && scrollY > innerHeight)).toBe(true);
  expect(errors).toEqual([]);
});

test("without WebGL the landing page is still readable", async ({ page }) => {
  await page.addInitScript(() => {
    HTMLCanvasElement.prototype.getContext = () => null;
  });
  await page.goto("/");
  await expect(page.getByRole("region", { name: "A run of the Refund store example" })).toHaveAttribute("data-flat", "true");
  await expect(page.getByRole("heading", { name: "Go back to the decision." })).toBeVisible();
  await expect(page.getByRole("banner").getByRole("link", signIn)).toBeVisible();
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
