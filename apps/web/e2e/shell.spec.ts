import { expect, test } from "@playwright/test";
import { bench, copyExample, menu, tab } from "./helpers";

test("each page has its title, and a link moves the focus to the heading", async ({ page, request }) => {
  const { id } = await copyExample(request, "Titled");
  await page.goto("/");
  await expect(page).toHaveTitle("Projects · TraceBench");
  await expect(page.getByRole("heading", { level: 1 })).not.toBeFocused();
  await menu(page, "Traces");
  await expect(page).toHaveTitle("Traces · TraceBench");
  await expect(page.getByRole("heading", { level: 1, name: "Traces" })).toBeFocused();
  await page.goto(`/projects/${id}`);
  await expect(page).toHaveTitle("Titled · Results · TraceBench");
  await tab(page, "Tests");
  await expect(page).toHaveTitle("Titled · Tests · TraceBench");
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  await tab(page, "Settings");
  await expect(page).toHaveTitle("Titled · Settings · TraceBench");
});

test("a page that breaks says so in Spanish and keeps the menu", async ({ page, request }) => {
  const { id } = await copyExample(request);
  const run = Object.values((await bench(request, id)).versions[0]!.results)[0]!.id;
  await page.addInitScript(() => localStorage.setItem("lang", "es"));
  await page.route(`**/api/traces/${run}`, async (r) => {
    const trace = await (await r.fetch()).json();
    await r.fulfill({ json: { ...trace, checks: null } });
  });
  await page.goto(`/traces/${run}`);
  await expect(page.getByRole("heading", { level: 1, name: "Algo falló en esta página" })).toBeVisible();
  await page.getByRole("navigation", { name: "Principal" }).getByRole("link", { name: "Trazas" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Trazas" })).toBeVisible();
});

test("without a server it says so in Spanish, and tries again", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("lang", "es"));
  await page.route("**/api/**", (r) => r.abort());
  await page.goto("/");
  await expect(page.getByText("No se pudo conectar con el servidor.")).toBeVisible();
  await page.unroute("**/api/**");
  await page.getByRole("button", { name: "Reintentar" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Proyectos" })).toBeVisible();
});

test("another language keeps the page and what was being written", async ({ page, request }) => {
  const { id } = await copyExample(request, "Bilingual");
  await page.goto(`/projects/${id}`);
  await page.evaluate(() => Object.assign(window, { same: true }));
  const prompt = page.locator("main textarea").first();
  await prompt.fill("Half a sentence");
  const pick = async (from: string, to: string) => {
    await page.getByRole("combobox", { name: from }).first().click();
    await page.getByRole("option", { name: to }).click();
  };
  await pick("Language", "Español");
  await expect(page).toHaveTitle("Bilingual · Resultados · TraceBench");
  await expect(page.locator("html")).toHaveAttribute("lang", "es");
  await expect(prompt).toHaveValue("Half a sentence");
  // The tests and tools are memoized, and have texts of their own.
  await page.getByRole("navigation", { name: "Proyecto", exact: true }).getByRole("link", { name: "Herramientas" }).click();
  await page.getByText("lookup_order", { exact: true }).first().click();
  await expect(page.getByRole("combobox").filter({ hasText: "Texto" }).first()).toBeVisible();
  await pick("Idioma", "English");
  await expect(page.getByRole("combobox").filter({ hasText: "Text" }).first()).toBeVisible();
  await expect(page.locator("main")).not.toContainText("Herramienta");
  expect(await page.evaluate(() => "same" in window)).toBe(true);
});

test("the sidebar collapses, persists across reload, and expands again", async ({ page }) => {
  await page.goto("/");
  const side = page.getByRole("complementary", { name: "Menu" });
  const before = (await side.boundingBox())!.width;
  await page.getByRole("button", { name: "Collapse sidebar" }).click();
  await expect(page.getByRole("button", { name: "Expand sidebar" })).toBeVisible();
  await page.waitForTimeout(220);
  const collapsed = (await side.boundingBox())!.width;
  expect(collapsed).toBeLessThan(before);
  await page.reload();
  await expect(page.getByRole("button", { name: "Expand sidebar" })).toBeVisible();
  await menu(page, "Traces");
  await expect(page.getByRole("heading", { level: 1, name: "Traces" })).toBeVisible();
  await page.getByRole("button", { name: "Expand sidebar" }).click();
  await expect(page.getByRole("button", { name: "Collapse sidebar" })).toBeVisible();
});
