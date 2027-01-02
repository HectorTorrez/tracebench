import { expect, test } from "@playwright/test";

const port = Number(process.env.E2E_PORT ?? 4689) + 1;
const site = `http://127.0.0.1:${port}`;
test.use({ baseURL: site, storageState: { cookies: [], origins: [{ origin: site, localStorage: [{ name: "lang", value: "en" }] }] } });

const signIn = { name: "Sign in with GitHub" };

const headline = "You fixed one case. Which one did you break?";

test("the landing page shows what a limit fixes and breaks, and changes language in place", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: headline })).toBeVisible();
  const demo = page.getByRole("region", { name: "The Refund store example" });
  const limit = demo.getByRole("slider");
  const row = (title: string) => demo.getByRole("listitem").filter({ hasText: title });
  await expect(limit).toHaveValue("500");
  await expect(demo.getByRole("status")).toContainText("4 of 8 pass");
  await expect(row("Expensive order")).toContainText("Broken");
  await limit.fill("200");
  await expect(demo.getByRole("status")).toContainText("5 of 8 pass");
  await expect(row("Simple refund")).toContainText("Fixed");
  await limit.fill("40");
  await expect(row("Simple refund")).toContainText("Fails");
  await expect(row("Expensive order")).toContainText("Passes");
  await page.evaluate(() => Object.assign(window, { same: true }));
  await page.getByRole("banner").getByRole("button", { name: "Español" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Arreglaste un caso. ¿Cuál rompiste?" })).toBeVisible();
  await expect(page.getByRole("slider")).toHaveValue("40");
  expect(await page.evaluate(() => "same" in window)).toBe(true);
  expect(errors).toEqual([]);
});

test("the landing page holds still for those who ask for less motion", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");
  await expect(page.getByRole("slider")).toHaveValue("500");
  await expect(page.getByRole("status").first()).toContainText("4 of 8 pass");
});

test("the landing page fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto("/");
  await expect(page.getByRole("slider")).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
});

test("signs in with GitHub, stays in after a reload and signs out", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("banner").getByRole("link", signIn).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await page.reload();
  await page.getByRole("link", { name: "Account", exact: true }).click();
  await expect(page.getByText(/Signed in as person-\d+\./)).toBeVisible();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { level: 1, name: headline })).toBeVisible();
});

test("a link to a project asks for the sign-in, once", async ({ page }) => {
  let loads = 0;
  page.on("load", () => loads++);
  await page.goto("/projects/someone-elses");
  await expect(page.getByRole("heading", { level: 1, name: "Sign in to continue" })).toBeVisible();
  await page.waitForLoadState("networkidle");
  expect(loads).toBe(1);
});

test("an invitation still works for someone who has to sign in first", async ({ page, browser }) => {
  await page.goto("/auth/login");
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  const team = (await (await page.request.post("/api/teams", { data: { name: "Bakers" } })).json()) as { id: string };
  const { url } = (await (await page.request.post(`/api/teams/${team.id}/invites`, { data: {} })).json()) as { url: string };

  const guestContext = await browser.newContext();
  try {
    const guest = await guestContext.newPage();
    await guest.goto(new URL(url, site).href);
    await expect(guest.getByRole("heading", { level: 1, name: "Sign in to join the team" })).toBeVisible();
    await guest.getByRole("link", signIn).click();
    await expect(guest.getByText("Joined Bakers")).toBeVisible();
  } finally {
    await guestContext.close();
  }
});

test("the owner of a team, who can't leave it, deletes it after confirming", async ({ page }) => {
  await page.goto("/auth/login");
  await page.goto("/team");
  await page.getByPlaceholder("New team name").fill("Painters");
  await page.getByRole("button", { name: "Create team" }).click();
  const card = page.locator(".team-card").filter({ hasText: "Painters" });
  const remove = card.getByRole("button", { name: "Delete team" });
  await expect(remove).toBeVisible();
  await expect(card.getByRole("button", { name: "Leave" })).toBeHidden();
  const dialog = page.getByRole("alertdialog");
  await remove.click();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(card).toBeVisible();
  await remove.click();
  await dialog.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(page.getByText("Team deleted")).toBeVisible();
  await expect(card).toBeHidden();
  await expect(page.getByText("Create a team to share projects")).toBeVisible();
});

test("says so when GitHub doesn't let them in", async ({ page, context }) => {
  await context.addCookies([{ name: "cancel", value: "1", url: site }]);
  await page.goto("/traces");
  await page.getByRole("link", signIn).click();
  await expect(page.getByText("GitHub didn't complete the sign-in. Try again.")).toBeVisible();
  await expect(page).toHaveURL("/traces");
});

test("an agent behind a tunnel gets its key after its address, and loses it with another address", async ({ page }) => {
  await page.goto("/auth/login");
  const { id } = (await (await page.request.post("/api/projects", { data: { name: "Tunnel", agentUrl: "https://one.example" } })).json()) as { id: string };
  await page.goto(`/projects/${id}/setup?tab=settings`);
  await expect(page.locator(".setup .steps").first()).toHaveText(/Connect your computer.*Agent URL.*Create a key.*Send message/s);
  await page.getByRole("button", { name: "Create a key" }).click();
  const command = page.getByText(/^AGENT_KEY="[0-9a-f]{48}" node examples/);
  await expect(command).toBeVisible();
  await expect(page.getByText("Saved in TraceBench — you don't need to paste it here.")).toBeVisible();
  await page.getByLabel("Agent URL").fill("http://one.example");
  await expect(page.getByText("This server requires a public https:// address or a localhost address")).toBeVisible();
  await page.getByLabel("Agent URL").fill("http://localhost:4710");
  await expect(page.getByText("This server requires a public https:// address or a localhost address")).toBeHidden();
  await page.getByLabel("Agent URL").fill("https://two.example");
  await expect(command).toBeHidden();
  await expect(page.getByRole("button", { name: "Create a key" })).toBeEnabled();
});

test("connects a computer with a plan, chooses its model and disconnects it", async ({ page }) => {
  await page.goto("/auth/login");
  await page.goto("/account");
  await expect(page.getByText("No computer is connected.")).toBeVisible();
  await expect(page.getByText("claude auth status", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "ChatGPT", exact: true }).click();
  await expect(page.getByText("codex login status", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Antigravity", exact: true }).click();
  await expect(page.getByText("agy login --status", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Ollama", exact: true }).click();
  await expect(page.getByText("ollama list", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "OpenCode", exact: true }).click();
  await expect(page.getByText("opencode models", { exact: true })).toBeVisible();

  const created = page.waitForResponse((r) => r.url().endsWith("/api/account/computer") && r.request().method() === "POST");
  await page.getByRole("button", { name: "Connect a computer" }).click();
  const { key } = (await (await created).json()) as { key: string };
  await expect(page.getByText(`curl -fsSL ${site}/install.sh | sh -s -- ${site}`, { exact: true })).toBeVisible();
  await expect(page.getByText(key)).toBeVisible();

  const alive = await page.request.post("/api/connect/alive", {
    headers: { Authorization: `Bearer ${key}` },
    data: {
      computer: "pc",
      name: "laptop",
      models: [
        "claude-code/claude-opus-5-6",
        "codex/gpt-6-luna",
        "antigravity/gemini-helium-high",
        "ollama/llama3.2",
        "opencode/anthropic/claude-sonnet-4-5",
      ],
      first: true,
    },
  });
  expect(alive.ok()).toBe(true);
  await expect(page.getByText("Connected: laptop, with Claude Code, Codex, Antigravity CLI, Ollama, OpenCode.")).toBeVisible();
  await expect(page.getByText(key)).toBeHidden();
  await page.getByRole("combobox", { name: "Provider" }).click();
  await page.getByRole("option", { name: "Connected computer" }).click();
  await page.getByRole("combobox", { name: "Model" }).click();
  await expect(page.getByRole("option", { name: "gemini-helium-high (your Google plan)" })).toBeVisible();
  await expect(page.getByRole("option", { name: "llama3.2 (Ollama)" })).toBeVisible();
  await expect(page.getByRole("option", { name: "anthropic/claude-sonnet-4-5 (OpenCode)" })).toBeVisible();
  await page.getByRole("option", { name: "gpt-6-luna (your ChatGPT plan)" }).click();
  await expect(page.getByLabel("Anthropic API key")).toBeHidden();
  await page.getByRole("button", { name: "Save model" }).click();
  await expect(page.getByText("Model saved")).toBeVisible();

  await page.getByRole("button", { name: "Disconnect" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByText("Your computer isn't connected, so this model can't run now.")).toBeVisible();
});

test("signs out directly from the sidebar user menu", async ({ page }) => {
  await page.goto("/auth/login");
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await page.getByRole("button", { name: "Account menu" }).click();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { level: 1, name: headline })).toBeVisible();
});
