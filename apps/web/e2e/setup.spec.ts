import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, test } from "@playwright/test";
import { bench, comeBack, copyExample, menu, saved, tab } from "./helpers";

test("an unsaved edit survives a failed refresh, and saves once the server returns", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=cases`);
  await page.locator("details.item > summary").first().click();
  await page.route("**/api/**", (r) => r.abort());
  const name = page.getByLabel("Test name").first();
  await name.fill("My unsaved edit");
  await expect(page.getByRole("status").filter({ hasText: "Your changes weren't saved" })).toBeVisible();
  await comeBack(page);
  await expect(page.getByText("this page may be out of date")).toBeVisible();
  await expect(name).toHaveValue("My unsaved edit");
  expect((await bench(request, id)).project.cases[0]!.title).not.toBe("My unsaved edit");

  await page.unroute("**/api/**");
  await saved(page);
  await expect(page.getByText("this page may be out of date")).toBeHidden();
  await expect(name).toHaveValue("My unsaved edit");
  expect((await bench(request, id)).project.cases[0]!.title).toBe("My unsaved edit");
});

test("renaming a project after a run keeps the prompt of the run", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=settings`);
  await expect(page.getByLabel("Project name")).toBeVisible();
  const text = "Refund at once.\nThe prompt of the last run.";
  expect((await request.post(`/api/projects/${id}/versions`, { data: { text } })).ok()).toBe(true);
  await page.getByLabel("Project name").fill("Renamed");
  await saved(page);
  const { project } = await bench(request, id);
  expect(project.name).toBe("Renamed");
  expect(project.prompt).toBe(text);
});

test("leaving with a save that fails asks first", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=settings`);
  await page.route(`**/api/projects/${id}`, async (r) => {
    if (r.request().method() !== "PUT") return r.fallback();
    await new Promise((done) => setTimeout(done, 1_000));
    await r.abort();
  });
  await page.getByLabel("Project name").fill("Never saved");
  await expect(page.getByRole("button", { name: "Saving…" })).toBeVisible();
  await menu(page, "Traces");
  const question = page.getByRole("alertdialog", { name: "Leave without saving?" });
  await expect(question).toBeVisible();
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByLabel("Project name")).toHaveValue("Never saved");
});

test("leaving with a name that isn't valid asks first", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=tools`);
  await page.locator("[data-tab=tools] details.item > summary").first().click();
  await page.locator("[data-tab=tools]").getByLabel("Name", { exact: true }).first().fill("look up");
  await menu(page, "Traces");
  const question = page.getByRole("alertdialog", { name: "Leave without saving?" });
  await question.getByRole("button", { name: "Leave" }).click();
  await expect(page).toHaveURL(/\/traces/);
});

test("looking around without changing anything never asks", async ({ page, request }) => {
  const { id } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=tools`);
  await page.locator("[data-tab=tools] details.item > summary").first().click();
  await tab(page, "Settings");
  await menu(page, "Traces");
  await expect(page).toHaveURL(/\/traces/);
});

test("a change made in another tab isn't overwritten", async ({ page, request }) => {
  const { id } = await copyExample(request);
  const elsewhere = async (name: string) => {
    const { project } = await bench(request, id);
    expect((await request.put(`/api/projects/${id}`, { data: { ...project, name } })).ok()).toBe(true);
  };
  await page.goto(`/projects/${id}/setup?tab=settings`);
  const name = page.getByLabel("Project name");
  await expect(name).toBeVisible();

  await elsewhere("From the other tab");
  await name.fill("From this tab");
  const conflict = page.getByRole("alert").filter({ hasText: "This project changed somewhere else" });
  await expect(conflict).toBeVisible();
  expect((await bench(request, id)).project.name).toBe("From the other tab");
  await expect(name).toHaveValue("From this tab");
  await conflict.getByRole("button", { name: "Keep mine" }).click();
  await saved(page);
  expect((await bench(request, id)).project.name).toBe("From this tab");

  await elsewhere("Again from the other tab");
  await name.fill("Discarded");
  await conflict.getByRole("button", { name: "Load the latest" }).click();
  await expect(name).toHaveValue("Again from the other tab");
  await expect(conflict).toBeHidden();
  await name.fill("Saves again");
  await saved(page);
  expect((await bench(request, id)).project.name).toBe("Saves again");
});

test("a removed test or tool can be put back", async ({ page, request }) => {
  const { id, cases, tools } = await copyExample(request);
  await page.goto(`/projects/${id}/setup?tab=cases`);
  const rows = page.locator("[data-tab=cases] details.item > summary strong");
  await rows.nth(1).click();
  await page.getByRole("button", { name: "Remove this test" }).click();
  await expect(rows).toHaveCount(cases.length - 1);
  await saved(page);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(rows).toHaveText(cases.map((c) => c.title));

  await tab(page, "Tools");
  const used = tools.findIndex((t) => cases.some((c) => c.checks.some((k) => k.tool === t.name)));
  await page.locator("[data-tab=tools] details.item > summary").nth(used).click();
  await page.getByRole("button", { name: "Remove this tool" }).click();
  await page.getByRole("alertdialog", { name: "Remove this tool" }).getByRole("button", { name: "Remove" }).click();
  const names = page.locator("[data-tab=tools] details.item > summary code");
  await expect(names).toHaveCount(tools.length - 1);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(names).toHaveText(tools.map((t) => t.name));
  await saved(page);
  const { project } = await bench(request, id);
  expect(project.cases).toEqual(cases);
  expect(project.tools).toEqual(tools);
});

test("an agent of your own needs no mock responses", async ({ page, request }) => {
  const res = await request.post("/api/projects", { data: { name: "Own agent", agentUrl: "http://localhost:4799" } });
  const { id } = (await res.json()) as { id: string };
  await page.goto(`/projects/${id}/setup?tab=tools`);
  await page.getByRole("button", { name: "Add tool" }).click();
  const name = page.locator("[data-tab=tools]").getByLabel("Name", { exact: true });
  await expect(name).toBeFocused();
  await name.fill("get_forecast");
  await expect(page.getByRole("heading", { name: "Mock responses" })).toHaveCount(0);
  await expect.poll(async () => (await bench(request, id)).project.tools.map((t) => t.name)).toEqual(["get_forecast"]);
});

test("a project that nothing can run says so before it is written", async ({ page, request }) => {
  const res = await request.post("/api/projects", { data: { name: "Mine" } });
  const { id } = (await res.json()) as { id: string };
  await page.goto(`/projects/${id}/setup?tab=cases`);
  await expect(page.getByText("nothing can run them yet")).toBeVisible();
  await page.getByText("With my Claude or ChatGPT subscription").filter({ visible: true }).click();
  await expect(page.getByText("MODEL=claude-code/claude-opus-5-6 make start").filter({ visible: true })).toBeVisible();
  await page.getByText("With an API key or a local model").filter({ visible: true }).click();
  await expect(page.getByText("OPENAI_BASE_URL").filter({ visible: true })).toBeVisible();
});

test("an agent on a subscription is explained, and one that is off says how to start it", async ({ page, request }) => {
  const res = await request.post("/api/projects", { data: { name: "Plan agent", agentUrl: "http://localhost:4798" } });
  const { id } = (await res.json()) as { id: string };
  await page.goto(`/projects/${id}/setup?tab=settings`);
  await expect(page.getByText("Start your agent in a terminal and leave it open")).toBeVisible();
  await page.getByText("My agent uses my Claude or ChatGPT subscription").click();
  await expect(page.getByText("claude auth status", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Send message" }).click();
  const fixes = page.getByRole("region", { name: "How to fix it" });
  await expect(fixes.getByText("node examples/pizzeria-agent/agent.mjs")).toBeVisible();
});

test("a created agent key is saved, comes inside the command and is the one the agent receives", async ({ page, request }) => {
  let received: string | undefined;
  const agent = createServer((req, res) => {
    received = req.headers.authorization;
    res.setHeader("Content-Type", "application/json").end(JSON.stringify({ reply: "Hi" }));
  });
  await new Promise<void>((ready) => agent.listen(0, "127.0.0.1", ready));
  try {
    const port = (agent.address() as AddressInfo).port;
    const { id } = (await (await request.post("/api/projects", { data: { name: "Keyed", agentUrl: `http://127.0.0.1:${port}` } })).json()) as { id: string };
    await page.goto(`/projects/${id}/setup?tab=settings`);
    await page.getByText("Agent key (optional — not needed on localhost)").click();
    await page.getByRole("button", { name: "Create a key" }).click();
    const command = page.getByText(/^AGENT_KEY="[0-9a-f]{48}" node examples/);
    await expect(command).toBeVisible();
    const key = (await command.innerText()).split('"')[1];
    await page.getByRole("button", { name: "Send message" }).click();
    await expect(page.getByText("It answered")).toBeVisible();
    expect(received).toBe(`Bearer ${key}`);

    const url = page.getByLabel("Agent URL");
    await url.fill(`http://localhost:${port}`);
    await saved(page);
    await expect(command).toBeHidden();
    await expect(page.getByRole("button", { name: "Create a key" })).toBeEnabled();
  } finally {
    agent.close();
  }
});

test("a failed run of a real agent suggests a rule, which goes to the prompt", async ({ page, request }) => {
  const agent = createServer((_, res) => res.setHeader("Content-Type", "application/json").end(JSON.stringify({ reply: "Done", toolCalls: [{ name: "cancel", args: {} }] })));
  await new Promise<void>((ready) => agent.listen(0, "127.0.0.1", ready));
  try {
    const project = {
      version: 1, name: "Pizzeria", prompt: "Be kind.", agentUrl: `http://127.0.0.1:${(agent.address() as AddressInfo).port}`,
      tools: [{ name: "cancel", description: "Cancels", effect: true, params: [], responses: [] }],
      cases: [{ id: "late", title: "Too late", message: "Cancel it", expect: "It says no", checks: [{ kind: "not_called", tool: "cancel" }] }],
    };
    const { id } = (await (await request.post("/api/projects", { data: { name: project.name, project } })).json()) as { id: string };
    await page.goto(`/projects/${id}`);
    await page.getByRole("button", { name: "Run 1 test" }).click();
    await page.getByRole("link", { name: "See what went wrong" }).click();
    const fixes = page.getByRole("region", { name: "How to fix it" });
    await expect(fixes.getByText("cancel changes something for real.")).toBeVisible();
    await fixes.getByRole("button", { name: "Add it to the prompt" }).click();
    await expect(page.locator("#prompt")).toHaveValue("Be kind.\nIn cases like “Too late”: don't use cancel. What's right: It says no");
  } finally {
    agent.close();
  }
});
