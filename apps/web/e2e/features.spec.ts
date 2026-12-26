import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { readFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import { bench, copyExample, saved, sendTrace, tab } from "./helpers";

test("the theme changes at once and stays after a reload", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/");
  const html = page.locator("html");
  await expect(html).toHaveAttribute("data-theme", "light");
  const theme = page.getByRole("complementary", { name: "Menu" }).getByRole("group", { name: "Theme" });
  await theme.getByRole("button", { name: "Dark" }).click();
  await expect(html).toHaveAttribute("data-theme", "dark");
  await page.reload();
  await expect(html).toHaveAttribute("data-theme", "dark");
  await theme.getByRole("button", { name: "Like the system" }).click();
  await expect(html).toHaveAttribute("data-theme", "light");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(html).toHaveAttribute("data-theme", "dark");
});

test("the palette opens a project and a trace with the keyboard alone", async ({ page, request }) => {
  const name = `Palette ${crypto.randomUUID().slice(0, 8)}`;
  const { id } = await copyExample(request, name);
  const run = `run-${crypto.randomUUID().slice(0, 8)}`;
  const traceId = await sendTrace(request, run);
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.keyboard.press("ControlOrMeta+k");
  const field = page.getByRole("combobox", { name: "Search or run a command" });
  await field.fill(name.toUpperCase());
  await expect(page.getByRole("option", { name })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/projects/${id}$`));
  await expect(field).toBeHidden();
  await page.keyboard.press("ControlOrMeta+k");
  await field.fill(run);
  await expect(page.getByRole("option", { name: run })).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/traces/${traceId}`));
});

test("a shared report opens each run, goes home, and closes when it is revoked", async ({ page, request }) => {
  const name = `Shared ${crypto.randomUUID().slice(0, 8)}`;
  const { id } = await copyExample(request, name);
  const { versions } = await bench(request, id);
  const res = await request.post("/api/shares", { data: { kind: "version", targetId: String(versions.at(-1)!.id), projectId: id } });
  const { url } = (await res.json()) as { url: string };
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(url);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(`${name} v2`);
  await page.locator("a.cell").first().click();
  await expect(page.getByRole("heading", { name: /^Steps/ })).toBeVisible();
  await page.getByRole("link", { name: "Back to the report" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(`${name} v2`);
  await page.getByRole("link", { name: "TraceBench" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  expect(errors).toEqual([]);
  await page.goto("/team");
  await page.getByRole("button", { name: `Revoke the link of ${name}` }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Revoke" }).click();
  await expect(page.getByRole("link", { name: `${name} v2` })).toBeHidden();
  await page.goto(url);
  await expect(page.getByRole("heading", { name: "This shared link isn't available" })).toBeVisible();
});

test("traces are searched on the server, and the chosen ones deleted", async ({ page, request }) => {
  const mark = crypto.randomUUID().slice(0, 8);
  await sendTrace(request, `${mark}-one`);
  await sendTrace(request, `${mark}-two`);
  await page.goto("/traces");
  await page.getByRole("searchbox", { name: "Search by name" }).fill(mark.toUpperCase());
  await expect(page).toHaveURL(new RegExp(`q=${mark.toUpperCase()}`));
  await expect(page.locator(".list tbody tr")).toHaveCount(2);
  await page.reload();
  await expect(page.locator(".list tbody tr")).toHaveCount(2);
  await page.getByRole("checkbox", { name: `Select ${mark}-one` }).click();
  await page.getByRole("region", { name: "Selected traces" }).getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.locator(".list tbody tr")).toHaveCount(1);
  await expect(page.getByRole("link", { name: `${mark}-two` })).toBeVisible();
  await page.getByRole("group", { name: "Result" }).getByRole("button", { name: "No errors" }).click();
  await expect(page.getByRole("heading", { name: "No trace matches" })).toBeVisible();
  await page.getByRole("button", { name: "Clear the filters" }).click();
  await expect(page).toHaveURL(/\/traces$/);
});

test("an exported project can be imported again", async ({ page, request }) => {
  const name = `Export ${crypto.randomUUID().slice(0, 8)}`;
  const { id } = await copyExample(request, name);
  await page.goto(`/projects/${id}/setup?tab=settings`);
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export" }).click()]);
  expect(file.suggestedFilename()).toMatch(/^export-.*\.tracebench\.json$/);
  const path = await file.path();
  expect(JSON.parse(await readFile(path, "utf8"))).toMatchObject({ version: 1, name, example: "refunds" });
  await page.goto("/");
  await page.getByRole("button", { name: "New project" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("radio", { name: /A project from a .tracebench.json file/ }).click();
  await dialog.getByLabel("Project file").setInputFiles({ name: "x.json", mimeType: "application/json", buffer: Buffer.from("[]") });
  await expect(dialog.getByRole("alert")).toContainText("isn't a project file");
  await dialog.getByLabel("Project file").setInputFiles(path);
  await dialog.getByLabel("Project name").fill(`${name} again`);
  await dialog.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("heading", { level: 1, name: `${name} again` })).toBeVisible();
  const copy = await bench(request, /projects\/([^/?]+)/.exec(page.url())![1]!);
  expect(copy.project.cases).toHaveLength(8);
  expect(copy.versions).toHaveLength(0);
});

test("tests come from the rows of a spreadsheet, and a copy sits next to its original", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup`);
  await page.getByRole("button", { name: "Import tests" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Rows").fill('title\tmessage\tcontains\nPasted\tWhere is my order?\torder|date\nEmpty\t\t\n');
  await expect(dialog.getByText("1 test to add")).toBeVisible();
  await expect(dialog.getByText("left out: 1")).toBeVisible();
  await dialog.getByRole("button", { name: "Add 1 test" }).click();
  await expect(dialog).toBeHidden();
  await saved(page);
  await page.getByRole("searchbox", { name: "Search tests" }).fill("pasted");
  await expect(page.locator(".item:visible")).toHaveCount(1);
  await page.locator(".item:visible > summary").click();
  await page.getByRole("button", { name: "Duplicate this test" }).click();
  await expect(page.getByLabel("Test name").last()).toHaveValue("Pasted (copy)");
  await expect.poll(async () => (await bench(request, id)).project.cases.map((c) => c.title).slice(8)).toEqual(["Pasted", "Pasted (copy)"]);
  const { project } = await bench(request, id);
  expect(project.cases[8]!.checks.map((c) => c.text)).toEqual(["order", "date"]);
});

test("the results filter to what changed, and download as a spreadsheet", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}`);
  const rows = page.locator(".matrix tbody tr");
  await expect(rows).toHaveCount(8);
  const show = page.getByRole("group", { name: "Tests to show" });
  await show.getByRole("button", { name: /^Failing/ }).click();
  const failing = await rows.count();
  expect(failing).toBeGreaterThan(0);
  expect(failing).toBeLessThan(8);
  await expect(rows.locator("td:last-child a[data-ok=true]")).toHaveCount(0);
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export CSV" }).click()]);
  const csv = await readFile(await file.path(), "utf8");
  expect(csv).toContain("Test,Message to the agent,v1,v2");
  expect(csv.trim().split("\r\n")).toHaveLength(9);
});

test("an agent is tried before its tests run", async ({ page, request }) => {
  const agent = createServer((req, res) => {
    let body = "";
    req.on("data", (d) => (body += d));
    req.on("end", () => {
      const { message } = JSON.parse(body) as { message: string };
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ reply: `Heard: ${message}`, toolCalls: [{ name: "look_up", args: {}, result: {} }] }));
    });
  });
  await new Promise<void>((done) => agent.listen(0, "127.0.0.1", done));
  try {
    const agentUrl = `http://127.0.0.1:${(agent.address() as AddressInfo).port}/`;
    const { id } = (await (await request.post("/api/projects", { data: { name: "Own agent", agentUrl } })).json()) as { id: string };
    await page.goto(`/projects/${id}/setup`);
    await tab(page, "Settings");
    await page.getByLabel("Try the connection").fill("ping");
    await page.getByRole("button", { name: "Send message" }).click();
    await expect(page.getByText("Heard: ping")).toBeVisible();
    await expect(page.getByText("Tools it reported: look_up")).toBeVisible();
  } finally {
    agent.close();
  }
});

test("suggested tests are added only when chosen", async ({ page, request }) => {
  const { id } = await copyExample(request);
  // The server here has no real model, so what one would answer comes from the test.
  await page.route("**/api/config", async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), model: "real-1", simulated: false } });
  });
  const suggestion = (n: number, more: object) => ({
    case: { id: `suggested-${n}`, title: `Idea ${n}`, message: `Message ${n}`, expect: "", checks: [{ kind: "replies" }] }, responses: [], why: "It could go wrong", ...more,
  });
  await page.route("**/suggest", (route) => route.fulfill({ json: { suggestions: [suggestion(1, {}), suggestion(2, {}), suggestion(3, { question: "Is this allowed?" })] } }));
  await page.goto(`/projects/${id}/setup`);
  await page.getByRole("button", { name: "Suggest tests" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Suggest", exact: true }).click();
  await expect(dialog.getByRole("checkbox", { name: "Idea 3" })).not.toBeChecked();
  await dialog.getByRole("checkbox", { name: "Idea 1" }).click();
  expect((await bench(request, id)).project.cases).toHaveLength(8);
  await dialog.getByRole("button", { name: "Add 1 test" }).click();
  await expect(dialog).toBeHidden();
  await saved(page);
  expect((await bench(request, id)).project.cases.map((c) => c.title).slice(8)).toEqual(["Idea 2"]);
});

test("the simulated model can't suggest tests, and the page says so", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup`);
  await page.getByRole("button", { name: "Suggest tests" }).click();
  await expect(page.getByRole("dialog").getByText("this needs a real one")).toBeVisible();
  await expect(page.getByRole("dialog").getByRole("button", { name: "Suggest", exact: true })).toBeDisabled();
});
