import { expect, test } from "@playwright/test";
import { bench, copyExample, menu } from "./helpers";

const prompt = "#prompt";
const slowRunsUrl = "**/versions";

test("editing the prompt and running adds a version, and a result opens its run", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}`);
  const box = page.locator(prompt);
  await box.fill(`${await box.inputValue()}\nBe brief.`);
  await page.getByRole("button", { name: "Run 8 tests" }).click();
  await expect(page.getByRole("columnheader", { name: /v3/ })).toBeVisible();
  const { versions } = await bench(request, id);
  const good = Object.values(versions.at(-1)!.results).filter((r) => r.checks.every((c) => c.pass)).length;
  await expect(page.locator(".summary")).toContainText(new RegExp(`${good}\\s*of 8`));
  await page.locator(".matrix tbody tr").first().locator("a.cell").last().click();
  await expect(page).toHaveURL(/\/traces\//);
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
});

test("text typed during a run stays", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.route(slowRunsUrl, async (r) => {
    await new Promise((done) => setTimeout(done, 1_500));
    await r.continue();
  });
  await page.goto(`/projects/${id}`);
  const box = page.locator(prompt);
  await box.fill("Refund at once.");
  await page.getByRole("button", { name: "Run 8 tests" }).click();
  await expect(page.getByText("Running…").first()).toBeVisible();
  await box.fill("Refund at once. And my next idea.");
  await expect(page.getByRole("columnheader", { name: /v3/ })).toBeVisible();
  await expect(box).toHaveValue("Refund at once. And my next idea.");
});

test("coming back during a run shows it, and it can't start twice", async ({ page, request }) => {
  const { id } = await copyExample(request);
  let runs = 0;
  await page.route(slowRunsUrl, async (r) => {
    runs++;
    await new Promise((done) => setTimeout(done, 3_000));
    await r.continue();
  });
  await page.goto(`/projects/${id}`);
  await page.locator(prompt).fill("Refund at once.");
  await page.getByRole("button", { name: "Run 8 tests" }).click();
  await menu(page, "Traces");
  await expect(page).toHaveURL(/\/traces/);
  await page.goBack();
  await expect(page.getByText("Running…").first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Run 8 tests" })).toHaveCount(0);
  await expect(page.getByRole("columnheader", { name: /v3/ })).toBeVisible();
  expect(runs).toBe(1);
});
