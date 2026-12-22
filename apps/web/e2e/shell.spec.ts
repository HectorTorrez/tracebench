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
