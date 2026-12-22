import { type APIRequestContext, expect, test } from "@playwright/test";
import { bench, copyExample, menu } from "./helpers";

/** A run as an OpenTelemetry exporter sends it: the tool fails and nobody answers. */
async function sendTrace(request: APIRequestContext) {
  const traceId = crypto.randomUUID().replaceAll("-", "");
  const at = (ms: number) => String(BigInt(Date.now() + ms) * 1_000_000n);
  const attributes = (values: Record<string, string>) => Object.entries(values).map(([key, stringValue]) => ({ key, value: { stringValue } }));
  const root = "a000000000000001";
  const res = await request.post("/v1/traces", { data: { resourceSpans: [{ scopeSpans: [{ spans: [
    { traceId, spanId: root, name: "weather-agent", startTimeUnixNano: at(0), endTimeUnixNano: at(900), attributes: attributes({ "gen_ai.operation.name": "invoke_agent" }) },
    { traceId, spanId: "a000000000000002", parentSpanId: root, name: "chat", startTimeUnixNano: at(10), endTimeUnixNano: at(400),
      attributes: attributes({ "gen_ai.operation.name": "chat", "gen_ai.input.messages": JSON.stringify([{ role: "user", content: "Will it rain in Lima?" }]) }) },
    { traceId, spanId: "a000000000000003", parentSpanId: root, name: "get_forecast", startTimeUnixNano: at(410), endTimeUnixNano: at(890), status: { code: 2, message: "timed out" },
      attributes: attributes({ "gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "get_forecast", "gen_ai.tool.call.arguments": '{"city":"Lima"}' }) },
  ] }] }] } });
  expect(res.ok()).toBe(true);
  return traceId;
}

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

/** A failed run of the first version, and a prompt that makes it pass. */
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
  // The result shows here, with a link: nobody is moved to another page.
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
