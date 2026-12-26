import { expect, test } from "@playwright/test";
import { bench, comeBack, copyExample, menu, sendTrace } from "./helpers";

test("the tokens say when they are loading, failed or empty", async ({ page }) => {
  let answer = () => {};
  const waiting = new Promise<void>((resolve) => (answer = resolve));
  let status = 400;
  await page.route("**/api/tokens", async (r) => {
    await waiting;
    await r.fulfill(status === 400 ? { status, json: { error: "broken" } } : { json: [] });
  });
  await page.goto("/team");
  await expect(page.getByText("Loading tokens…")).toBeVisible();
  answer();
  const failed = page.getByRole("alert").filter({ hasText: "Couldn't open the tokens: broken" });
  await expect(failed).toBeVisible();
  status = 200;
  await failed.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByText("With a token, GitHub Actions can publish")).toBeVisible();
  await expect(failed).toBeHidden();
});

test("a slow refresh shows a line and keeps the page, and a failed one says how old it is", async ({ page, request }) => {
  const name = `Slow ${crypto.randomUUID().slice(0, 8)}`;
  await copyExample(request, name);
  await page.goto("/");
  const project = page.getByRole("main").getByRole("link", { name: new RegExp(name) });
  await expect(project).toBeVisible();
  let fail = () => {};
  const waiting = new Promise<void>((resolve) => (fail = resolve));
  await page.route("**/api/projects", async (r) => {
    await waiting;
    await r.abort();
  });
  const line = page.locator(".refreshing");
  await expect(line).toHaveAttribute("data-on", "false");
  await comeBack(page);
  await expect(line).toHaveAttribute("data-on", "true");
  await expect(project).toBeVisible();
  fail();
  await expect(page.getByText(/What you see is from \d/)).toBeVisible();
  await expect(project).toBeVisible();
  await page.unroute("**/api/projects");
  await expect(page.getByText(/What you see is from \d/)).toBeHidden({ timeout: 10_000 });
});

test("a deleted trace goes at once, and comes back if the server refuses", async ({ page, request }) => {
  const mark = crypto.randomUUID().slice(0, 8);
  await sendTrace(request, `${mark}-one`);
  await sendTrace(request, `${mark}-two`);
  let refuse = () => {};
  const waiting = new Promise<void>((resolve) => (refuse = resolve));
  await page.route("**/api/traces/delete", async (r) => {
    await waiting;
    await r.fulfill({ status: 500, json: { error: "disk full" } });
  });
  await page.goto(`/traces?q=${mark}`);
  const rows = page.locator(".list tbody tr");
  await expect(rows).toHaveCount(2);
  await page.getByRole("checkbox", { name: `Select ${mark}-one` }).click();
  await page.getByRole("region", { name: "Selected traces" }).getByRole("button", { name: "Delete" }).click();
  // The list refreshes on its own meanwhile, which must not bring it back.
  const refreshed = page.waitForResponse((r) => r.url().includes("/api/traces?"));
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(rows).toHaveCount(1);
  await refreshed;
  await expect(rows).toHaveCount(1);
  refuse();
  await expect(rows).toHaveCount(2);
  await expect(page.getByText("Disk full")).toBeVisible();
});

test("a new link is in the list of shared ones, even if it was just open", async ({ page, request }) => {
  const name = `Listed ${crypto.randomUUID().slice(0, 8)}`;
  const { id } = await copyExample(request, name);
  const { versions } = await bench(request, id);
  const run = Object.values(versions.at(-1)!.results)[0]!;
  await page.goto("/team");
  await expect(page.getByRole("heading", { name: "Shared links" })).toBeVisible();
  await page.getByRole("complementary").getByRole("link", { name: new RegExp(name) }).click();
  await page.locator(`a[href^="/traces/${run.id}"]`).first().click();
  const shared = page.waitForResponse((r) => r.url().endsWith("/api/shares") && r.request().method() === "POST");
  await page.getByRole("button", { name: "Share" }).click();
  const { token } = (await (await shared).json()) as { token: string };
  await menu(page, "CI & Sharing");
  await expect(page.locator(`a[href="/share/${token}"]`)).toBeVisible();
});

test("a deleted project leaves the menu and the list", async ({ page, request }) => {
  const name = `Gone ${crypto.randomUUID().slice(0, 8)}`;
  const { id } = await copyExample(request, name);
  const asked: string[] = [];
  await page.goto(`/projects/${id}/setup?tab=settings`);
  await page.getByRole("button", { name: "Delete the project" }).click();
  page.on("request", (r) => r.method() === "GET" && asked.push(new URL(r.url()).pathname));
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await expect(page.getByRole("link", { name: new RegExp(name) })).toHaveCount(0);
  await expect.poll(() => asked).toContain("/api/projects");
  expect(asked).not.toContain(`/api/projects/${id}`); // it isn't there anymore
});
