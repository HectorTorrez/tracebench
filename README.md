# TraceBench

Replay an AI agent's run step by step, change the prompt at the exact point where it went wrong, and see which eval tests the change fixes or breaks — in the browser or from the CLI in CI.

**Live demo:** [tracebench.hectortorrez.com](https://tracebench.hectortorrez.com)

![TraceBench eval results matrix](docs/images/eval-matrix.png)

![TraceBench step-by-step trace replay and prompt fork](docs/images/trace-replay.png)

## Quick start

Needs Go 1.27+, Node 24+ and pnpm.

```sh
pnpm install   # installs workspace dependencies
pnpm dev       # API on :4680, Vite with hot reload on :4681 (or: make dev)
pnpm start     # builds everything into one binary, http://localhost:4680 (or: make start)
pnpm test      # runs Go and web unit tests (or: make test)
make smoke     # builds the binary and runs the example CLI eval suite
make test-e2e  # runs Playwright end-to-end browser tests
```

Or run with Docker:

```sh
docker build -t tracebench .
docker run -p 4680:4680 -e ALLOW_NO_ACCOUNTS=1 -v tracebench-data:/data tracebench
```

This has no accounts, so whoever reaches the port can read every trace and spend your credits. To keep it to your own computer, publish the port with `-p 127.0.0.1:4680:4680`. Back up `/data`: it has the database and the key that decrypts its saved secrets.

## A one-minute tour

1. Open **Refund store**. Version 2 of its prompt fixed three tests and broke **Simple refund**.
2. Choose **See what went wrong**. The run opens on the decision that failed: a $40 approval limit is too low.
3. Choose **Try another prompt from here**, set the limit to $200 and continue. Earlier steps stay as they were; the rest runs again.
4. Run all tests with the new prompt. It becomes `v3` in the results matrix, where you can also compare any two versions side by side and inspect the line-by-line prompt diff.
5. Need to check for flakiness? Pick `3×`, `5×`, or `10×` next to **Run** to repeat every test and spot unstable cases.

**Appointment book** has the same kind of story in a hair salon.

Press ⌘K (Ctrl K) to jump to any project, trace or action, and `/` to search the page.

Tests can be pasted from a spreadsheet: **Tests → Import tests** reads the columns `title`, `message`, `contains`, `excludes`, `expect` and `judge`, and only `message` is required. **Settings** exports a project to the same `.tracebench.json` file the command line runs, and **New project** imports it.

**Tests → Suggest tests** asks a real model (see [below](#use-a-real-model)) for up to 8 tests that are missing, from the prompt, the tools and the tests you have. Each one says why it matters, and asks you when the prompt doesn't settle what should happen. You choose which to add: nothing is saved or run before that.

## Git-first local workflow, CLI & CI

The same single binary scaffolds projects in your repo, syncs the browser UI directly with your Git files, and runs evals headlessly in CI:

```sh
tracebench init                          # creates evals/<name>.tracebench.json + evals/prompt.md
tracebench init --example refunds        # scaffold the runnable Refund store example in Git
tracebench dev                           # local UI synced bidirectionally with *.tracebench.json
tracebench test                          # auto-discovers *.tracebench.json in the repo
tracebench test --list                   # list discovered projects and case IDs
tracebench test --filter refund          # run only matching cases
tracebench test --repeat 3 --baseline base.json --junit results.xml
tracebench test --models claude-sonnet-5-6,openai/gpt-4.1-mini evals/
tracebench test --publish https://tb.example --share --pr-comment report.md
tracebench test --json - --agent-url http://localhost:4700 evals/agent.tracebench.json
```

Other subcommands:

- `tracebench` — start the server and web UI
- `tracebench init [DIR]` — scaffold a Git-ready `*.tracebench.json` and `prompt.md` (`--name`, `--example`, `--agent-url`, `--force`)
- `tracebench dev [FILE|DIR...]` — start the local UI backed directly by project files on disk (`.tracebench/runs.db` holds runs; edits in UI or IDE sync live)
- `tracebench test [FILE|DIR...]` — run project files or auto-discovered `*.tracebench.json` (`--filter`, `--list`, `--models`, `--publish`, `--share`, `--pr-comment`, `--baseline`, `--repeat`, `--json`, `--junit`, `--agent-url`, `--db`, `AGENT_KEY`, `JUDGE_MODEL`, `TRACEBENCH_TOKEN`)
- `tracebench export PROJECT` — export a project from a running server as JSON
- `tracebench import FILE...` — import project files into a running server
- `tracebench connect [URL]` — let your account on a server run models with your own Claude or ChatGPT plan
- `tracebench version` / `tracebench help`

Exit codes: `0` passed, `1` a test failed, `2` wrong options or files, `3` couldn't run, `130` interrupted.

### Evaluators & realistic cases

- **Multi-turn conversations:** Add prior `history` (`user`/`assistant` turns) to any case; OTLP traces also preserve multi-turn history when converted into tests.
- **Complex tool parameters:** Tools support `string`, `number`, `integer`, `boolean`, `object`, and `array` parameters, prompts up to 128 KB, up to 100 tools, and up to 500 cases per project.
- **Checks:** `called`, `called_once`, `not_called`, `called_before` (tool call ordering), `replies`, `reply_contains`, `reply_excludes`, `reply_matches` (regex), `max_steps`, `max_latency_ms`, `max_cost_usd`, and `judge` (LLM-as-a-judge rubric with auditable reasoning via `JUDGE_MODEL` or the active model).
- **Prompt × Model comparison:** Pass `--models m1,m2` in CLI or set `MODELS=m1,m2` for `tracebench dev` to compare pass rate, latency, and cost across models side by side.

## Use a real model

By default, TraceBench uses a free simulated model (`sim-1`) for the two built-in examples. To run real models, set `MODEL`:

### Anthropic Claude

```sh
ant auth login   # or set ANTHROPIC_API_KEY
MODEL=claude-opus-5-6 DB_PATH=claude.db make start
```

### Your Claude or ChatGPT plan (no API key)

```sh
MODEL=claude-code/claude-opus-5-6 DB_PATH=claude-code.db make start
MODEL=codex/gpt-6-luna DB_PATH=codex.db make start
```

It runs the `claude` or `codex` command installed on your machine, with the session you already have, and counts towards that plan's usage. The models get no tools of their own, so a prompt can't touch your machine. Claude Code reports a cost at API prices; Codex reports none. `codex debug models` lists the models of your account.

On a server with accounts, each person uses their own plan: see [below](#each-person-with-their-own-plan).

### OpenAI & OpenAI-compatible servers (Ollama, OpenRouter, vLLM, etc.)

```sh
OPENAI_API_KEY=sk-... MODEL=openai/gpt-4.1-mini DB_PATH=openai.db make start

# Local Ollama (no API key required)
OPENAI_BASE_URL=http://localhost:11434/v1 MODEL=openai/llama3.2 DB_PATH=ollama.db make start
```

- **It costs money** (unless local). A version runs every test (multiplied by repeats). Nothing runs until you ask.
- **Results vary.** Use repeated runs (`3×`–`10×` or `--repeat`) to catch flaky prompts.
- **Compare models side by side.** Pass `--models m1,m2` to `tracebench test` or `tracebench dev` (or set `MODELS=m1,m2`) to compare pass rate, latency, and cost across models in the same project.

## Send your own traces (OTLP)

TraceBench accepts OpenTelemetry traces over **OTLP/HTTP** in both **Protobuf** (`application/x-protobuf`) and **JSON** (`application/json`), with optional `gzip` compression:

```sh
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://localhost:4680/v1/traces
OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf   # or http/json
```

It reads standard OpenTelemetry `gen_ai.*` spans as well as **OpenInference**, **OpenLLMetry**, and **Vercel AI SDK** formats. Try it with `./scripts/send-sample-trace.sh`.

**Traces → Send traces from your agent** has complete examples to copy and paste for **OpenAI** and **Anthropic** in Python, for the **Vercel AI SDK**, and for **Claude Code** with your subscription, with the address of your server already in them.

- **Fork received traces:** Open any received trace with LLM spans, pick the step where it went wrong, edit the prompt, and re-run from that point using the recorded conversation and tool outputs (requires a real `MODEL`).
- **Turn a failure into a test:** Choose **Create test** next to a failed trace. The message, prompt, and tool calls are pre-filled; you define what should have happened. The test appears in your project with an **Original** column scoring the received trace.

## Test your own agent

In a project's **Settings**, choose **My own agent** and set its URL (or pass `--agent-url` in the CLI). Each test is sent as a `POST` with your saved key as a Bearer token and `Traceparent` / `X-Tracebench-*` headers:

```json
{"message": "Will it rain in Lima?", "prompt": "the prompt in the project"}
```

The agent has two minutes to respond `200` with JSON:

```json
{
  "reply": "Probably not.",
  "model": "gpt-4.1-mini",
  "tokensIn": 120,
  "tokensOut": 24,
  "costUsd": 0.0002,
  "toolCalls": [
    {"name": "get_forecast", "args": {"city": "Lima"}, "result": {"rain": 5}, "durationMs": 120}
  ]
}
```

Only `reply` is required (`tool_calls` is also accepted as an alias for `toolCalls`, and failed calls use `error` instead of `result`). **The agent's own tools run for real.**

To try it locally, run `node examples/weather-agent/agent.mjs` and point a project at `http://localhost:4700`.

### An agent that uses your subscription

An agent doesn't need an API key if it asks Claude Code or Codex, with the session of your plan. `examples/pizzeria-agent` is a complete one:

```sh
claude auth status                         # if there is no session: claude auth login
node examples/pizzeria-agent/agent.mjs     # leave it open
```

Set the project's **Agent URL** to `http://localhost:4710` and leave **Agent key** empty. You only need one when the agent has a public address: save its URL, press **Create a key** and run the command you get, which already has the key in it. **Settings → My own agent** has these steps, also for a server with accounts, which needs a public `https` address.

When a run fails, its page suggests **how to fix it**: a rule for the prompt, what to check in the tool or how to start the agent again.

## Project layout

```text
apps/
  api/      # Go backend (HTTP API, CLI, SQLite store, OTLP ingestion, agent runner)
  web/      # React + Vite + TanStack Router + Tailwind / shadcn/ui frontend
examples/   # External weather agent and CLI project example (refund-store)
scripts/    # Dev runner and sample OTLP trace sender
```

## Language

The interface is in **Spanish** and **English** (it follows your browser, or English if it asks for neither; switch in the sidebar or on the landing page). `LOCALE=en` creates the built-in examples in English instead of Spanish when the server first starts. All UI strings live in [`apps/web/src/es.ts`](apps/web/src/es.ts) and are verified by tests.

## Self-hosting & multi-user accounts

By default, TraceBench listens on `127.0.0.1:4680` with no accounts. Binding to a non-loopback `ADDR` requires either GitHub accounts or `ALLOW_NO_ACCOUNTS=1` (for trusted private networks). Set `ALLOWED_HOSTS` if serving behind a custom hostname.

To enable GitHub sign-in so each person has isolated projects, traces, and encrypted API keys:

1. [Create a GitHub OAuth app](https://github.com/settings/applications/new) with callback URL `https://your-domain/auth/callback`.
2. Start behind HTTPS with:

```sh
GITHUB_CLIENT_ID=...
GITHUB_CLIENT_SECRET=...
SECRET_KEY=...          # openssl rand -hex 32 (encrypts stored API/agent keys)
ADDR=0.0.0.0:4680
DB_PATH=public.db       # use a fresh DB for multi-user mode
```

To try it on your machine, copy `.env.example` to `.env`, follow its steps and run `pnpm dev`. Accounts use their own database, `accounts-tracebench.db`.

- Signed-out visitors see the landing page at `/`. It is also at `/welcome` on any server.
- Each user brings their own plan or Anthropic key in **Account** (`MODEL` is rejected in multi-user mode).
- **Shared team workspaces:** Create teams in **Team & CI**, invite teammates via 7-day `/join/<token>` links, switch workspaces from the sidebar, and optionally configure a shared team model key and team OTLP trace key.
- **Shareable read-only links:** Share any trace replay or version report (`/share/<token>`) so teammates or reviewers can inspect failures and steps without signing in.
- **CI / PR publishing:** Generate a Bearer CI token in **Team & CI**, then run `TRACEBENCH_TOKEN=tb_ci_... tracebench test --publish https://your-domain --share --pr-comment report.md` in GitHub Actions to record PR/branch/commit history on the server and post a Markdown summary to pull requests.
- OTLP ingestion requires a per-user or per-team trace key (`Authorization: Bearer <key>`).
- External agent URLs must use HTTPS and public addresses (private IPs and redirects to private IPs are blocked).
- A health endpoint is available at `GET /healthz`.

### Each person with their own plan

In **Account**, choose **Connect a computer** and run the command it shows on the computer where you use Claude Code or Codex (macOS, Linux, or WSL on Windows):

```sh
curl -fsSL https://your-domain/install.sh | sh -s -- https://your-domain
```

It installs `tracebench` in `~/.local/bin`, without sudo, and connects. Your server gives the command itself, so it works with a private repository. The Docker image has it ready; without Docker, run `make downloads` and start the server with `DOWNLOADS=bin/downloads`.

It asks for the key once. Then the models of your Claude and ChatGPT plans appear in **Account → Model**. Keep the command open while you run tests; next time, `tracebench connect` is enough. It connects outwards, so there are no ports to open, and the server never gets your sign-in. In a team without a model of its own, each member's runs use their own plan.

Check the provider's terms before offering this to other people: Anthropic doesn't let third-party developers route requests through their users' plans.

See [`CONTRIBUTING.md`](CONTRIBUTING.md), [`SECURITY.md`](SECURITY.md), and [`CHANGELOG.md`](CHANGELOG.md) for development, security policy, and release history.

## License

[MIT](LICENSE)
