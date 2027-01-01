import { type APIRequestContext, expect, test } from "@playwright/test";
import { bench, copyExample, menu, sendTrace } from "./helpers";

test("a received trace becomes a test of a project", async ({ page, request }) => {
  const traceId = await sendTrace(request);
  await page.goto(`/traces/${traceId}`);
  await page.getByRole("button", { name: /^Create a test/ }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Message to the agent")).toHaveValue("Will it rain in Lima?");
  await dialog.getByLabel("Project name").fill("Weather");
  await dialog.getByLabel("Test name").fill("Rain in Lima");
  await dialog.getByRole("button", { name: "Create test" }).click();
  await expect(page).toHaveURL(/\/projects\//);
  await expect(page.getByRole("heading", { level: 1, name: "Weather" })).toBeFocused();
  await expect(page.getByText("Rain in Lima").first()).toBeVisible();
  const { project } = await bench(request, page.url().split("/").at(-1)!);
  expect(project.cases.map((c) => [c.title, c.traceId])).toEqual([["Rain in Lima", traceId]]);
});

test("Escape asks before it throws away a test being written", async ({ page, request }) => {
  await page.goto(`/traces/${await sendTrace(request)}`);
  await page.getByRole("button", { name: /^Create a test/ }).click();
  const title = page.getByRole("dialog").getByLabel("Test name");
  await title.fill("Half written");
  await page.keyboard.press("Escape");
  await page.getByRole("alertdialog", { name: "Close without finishing?" }).getByRole("button", { name: "Cancel" }).click();
  await expect(title).toHaveValue("Half written");
});

async function failure(request: APIRequestContext) {
  const { id } = await copyExample(request);
  const { versions } = await bench(request, id);
  const [first, second] = versions as [(typeof versions)[0], (typeof versions)[0]];
  const caseId = Object.keys(first.results).find((c) => first.results[c]!.checks.some((k) => !k.pass) && second.results[c]!.checks.every((k) => k.pass))!;
  return { id, run: first.results[caseId]!.id, better: `${second.text}\nBe brief.` };
}

test("a fork says if the new prompt fixes the run, and runs the other tests with it", async ({ page, request }) => {
  const { id, run, better } = await failure(request);
  await page.goto(`/traces/${run}`);
  await page.locator(".waterfall [data-kind=llm]").first().click();
  await page.getByRole("button", { name: "Try another prompt from here" }).click();
  await page.locator("#prompt").fill(better);
  await page.getByRole("button", { name: "Continue from this step" }).click();
  await expect(page.getByText("The new prompt fixes this run.")).toBeVisible();
  await page.getByRole("button", { name: "Run all tests with this prompt" }).click();
  await expect(page.getByText(/tests pass in v3/)).toBeVisible();
  await page.getByRole("link", { name: "See results" }).click();
  await expect(page).toHaveURL(new RegExp(`/projects/${id}$`));
  await expect(page.getByRole("columnheader", { name: /v3/ })).toBeVisible();
  await expect(page.locator("#prompt")).toHaveValue(better);
});

test("a fork that ends doesn't pull you back", async ({ page, request }) => {
  const { run, better } = await failure(request);
  await page.route("**/fork", async (r) => {
    await new Promise((done) => setTimeout(done, 1_000));
    await r.continue();
  });
  await page.goto(`/traces/${run}`);
  await page.locator(".waterfall [data-kind=llm]").first().click();
  await page.getByRole("button", { name: "Try another prompt from here" }).click();
  await page.locator("#prompt").fill(better);
  await page.getByRole("button", { name: "Continue from this step" }).click();
  const forked = page.waitForResponse("**/fork");
  await menu(page, "Projects");
  await forked;
  await page.waitForTimeout(500);
  await expect(page).toHaveURL(/\/$/);
});

test("a search with only numbers works from a link, typed and after a reload", async ({ page, request }) => {
  const number = "12345678901234567890";
  await sendTrace(request, `order ${number}`);
  const row = page.locator(".list tbody tr").filter({ hasText: number });
  await page.goto("/traces?q=18557544000");
  const search = page.getByRole("searchbox");
  await expect(search).toHaveValue("18557544000");
  await expect(row).toHaveCount(0);
  await search.fill(number);
  await expect(page).toHaveURL(`/traces?q=${number}`);
  await expect(row).toHaveCount(1);
  await page.reload();
  await expect(search).toHaveValue(number);
  await expect(row).toHaveCount(1);
});

test("the examples to send traces have this server's address", async ({ page, baseURL }) => {
  await page.goto("/traces");
  await page.getByRole("button", { name: "Send traces from your agent" }).click();
  const dialog = page.getByRole("dialog");
  for (const [sdk, code] of [["OpenAI (Python)", "OpenAIInstrumentor()"], ["Anthropic (Python)", "client.messages.create"], ["Vercel AI SDK", "registerTelemetry(new OpenTelemetry())"]] as const) {
    await dialog.getByRole("button", { name: sdk }).click();
    await expect(dialog.locator("pre").first()).toContainText(`export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT="${baseURL}/v1/traces"`);
    await expect(dialog.locator("pre").last()).toContainText(code);
  }
  await dialog.getByRole("button", { name: "Claude Code (your plan)" }).click();
  await expect(dialog.locator("pre").first()).toContainText(`export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT="${baseURL}/v1/traces"`);
  await expect(dialog.getByText("API_KEY")).toHaveCount(0);
});
