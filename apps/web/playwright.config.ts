import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

const port = Number(process.env.E2E_PORT ?? 4689);
const baseURL = `http://127.0.0.1:${port}`;
const binary = process.env.E2E_BINARY ?? fileURLToPath(new URL("../../bin/tracebench", import.meta.url));

if (!process.env.E2E_DIR) {
  const dir = mkdtempSync(join(tmpdir(), "tracebench-e2e-"));
  process.env.E2E_DIR = dir;
  mkdirSync(join(dir, "downloads"));
  for (const target of ["darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"]) writeFileSync(join(dir, "downloads", `tracebench_${target}.gz`), "");
  process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
}

export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  reporter: "list",
  use: {
    baseURL,
    storageState: { cookies: [], origins: [{ origin: baseURL, localStorage: [{ name: "lang", value: "en" }] }] },
    trace: "retain-on-failure",
    launchOptions: { executablePath: process.env.CHROMIUM_PATH || undefined },
  },
  webServer: [
    {
      command: JSON.stringify(binary),
      url: `${baseURL}/api/config`,
      env: { ADDR: `127.0.0.1:${port}`, DB_PATH: join(process.env.E2E_DIR!, "e2e.db"), LOCALE: "en", MODEL: "", GITHUB_CLIENT_ID: "", GITHUB_CLIENT_SECRET: "", SECRET_KEY: "" },
      gracefulShutdown: { signal: "SIGTERM", timeout: 5_000 },
    },
    {
      command: `node ${JSON.stringify(fileURLToPath(new URL("e2e/github.mjs", import.meta.url)))}`,
      url: `http://127.0.0.1:${port + 2}/`,
      env: { PORT: String(port + 2), CALLBACK: `http://127.0.0.1:${port + 1}/auth/callback` },
    },
    {
      command: JSON.stringify(binary),
      url: `http://127.0.0.1:${port + 1}/api/config`,
      env: {
        ADDR: `127.0.0.1:${port + 1}`, DB_PATH: join(process.env.E2E_DIR!, "accounts.db"), LOCALE: "en", MODEL: "", MODELS: "", DOWNLOADS: join(process.env.E2E_DIR!, "downloads"),
        GITHUB_CLIENT_ID: "e2e", GITHUB_CLIENT_SECRET: "e2e", SECRET_KEY: "e2e".repeat(12),
        GITHUB_URL: `http://127.0.0.1:${port + 2}`, GITHUB_API_URL: `http://127.0.0.1:${port + 2}`,
      },
      gracefulShutdown: { signal: "SIGTERM", timeout: 5_000 },
    },
  ],
});
