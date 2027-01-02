# Changelog

Notable changes to TraceBench. Versions follow [Semantic Versioning](https://semver.org).

## Unreleased

### Changed

- The first visit opens in the language of your browser, Spanish or English, and in English for any other. A language you chose before stays.

## [0.1.0] - 2027-01-01

### Added

- Open Graph and Twitter social preview metadata (`og:image`, `twitter:card`) plus UI screenshots and live demo link in the README.

- "Create a key", in the settings of an agent of your own: TraceBench makes the key, saves it and gives you the command that starts the example agent with it. You no longer make up a password and write it in two places.
- "Run failing" runs only the tests that fail, and "Share" in the results copies a link to the latest version.
- Provider switcher in Account and plan guides for connecting a computer with Claude Code, Codex (ChatGPT), Antigravity CLI (Google, the replacement of Gemini CLI), Ollama or OpenCode, plus full `tracebench connect` and `MODEL=` support for `antigravity/`, `ollama/` and `opencode/`.
- "How to fix it", under a run of a real agent or model that failed, and under the errors of an agent that can't run: a rule to add to the prompt, what to check in the tool, or the command to start it or sign in.
- Steps to use a Claude or ChatGPT subscription instead of an API key: for TraceBench's model, for an agent of your own, to connect a computer and to send the traces of Claude Code. They say what each key is for and which ones you don't need.
- On a server with accounts, each person can use their own Claude or ChatGPT plan: `tracebench connect` runs the models on their computer, with the Claude Code or Codex signed in there.
- The server gives its people an installer of the `tracebench` command, at `/install.sh`. The Docker image has it ready; elsewhere, set `DOWNLOADS`.
- `MODEL=claude-code/<model id>` and `MODEL=codex/<model id>` use the Claude Code or Codex session on your machine as the real model, without an API key.
- A landing page for servers with accounts, also at `/welcome`. It shows the product on a run of the Refund store example: change the limit in its prompt and see how the run and its tests change.
- One look for the app and the landing page: the same type and colours, with blue for what you change or pick.
- Signing in goes back to the page you opened, so an invitation to a team works for someone without a session.
- Changing the language no longer reloads the page, and keeps what you were writing.
- `pnpm dev` reads `.env`, to try GitHub accounts on your machine. See `.env.example`.
- "Suggest tests": a real model reads a project's prompt, tools and tests, and proposes the tests that are missing. You choose which to add; nothing is saved or run before that.
- Examples to copy and paste in "Send traces from your agent": OpenAI and Anthropic in Python, and the Vercel AI SDK.
- A command palette (⌘K or Ctrl K) that finds projects, pages and traces. `/` goes to the search of the page.
- Light, dark and system themes.
- The share of passing tests by version, as a chart in the results once there are more versions than the table shows.
- The results filter to the tests that fail or changed, and download as CSV.
- A line on top of the page while a slow refresh is on its way. When a refresh fails, the notice says what time the data is from.
- Tests can be imported from a CSV file or pasted from a spreadsheet, duplicated and searched.
- Projects can be exported to a `.tracebench.json` file, imported from one and duplicated in the web app.
- "Try the connection" in a project's settings sends one message to your agent before you run every test.
- Traces are searched and filtered on the server, and the filter is in the address. Received traces and forks can be deleted.
- A list of every shared link, where they can be copied and revoked.
- Shared team workspaces (`teams`, 7-day `/join/<token>` invite links, owner/member roles, sidebar workspace switcher, shared team model & OTLP trace keys).
- Read-only public share links (`/share/<token>`) for individual trace replays and full version/CI reports.
- CI/PR publishing: scoped API tokens (`tb_ci_...`), `POST /api/ci/publish`, and `tracebench test --publish URL --share --pr-comment FILE` with automatic Git/GitHub Actions metadata (`PR`, branch, commit, CI run link) displayed in the version matrix.
- Git-first local workflow: `tracebench init` scaffolds `*.tracebench.json` + `prompt.md`, and `tracebench dev` syncs the web UI bidirectionally with project files on disk (keeping runs in `.tracebench/runs.db`).
- `tracebench test` auto-discovers `*.tracebench.json` files, supports `--filter`, `--list`, and `--models` for side-by-side Prompt × Model comparison tables.
- Multi-turn conversation `history` on test cases (preserved from OTLP traces), `object`/`array` tool parameter types, and raised limits (128 KB prompts, 100 tools, 500 cases).
- Advanced checks: `called_before`, `reply_matches` (regex), `max_steps`, `max_latency_ms`, `max_cost_usd`, and `judge` (LLM-as-a-judge via `JUDGE_MODEL` or active model).
- `tracebench test` runs the tests of project files kept in git, without a server. It has exit codes for CI, a baseline, and results as text, JSON or JUnit.
- `tracebench export` and `tracebench import` move projects between a running server and files.
- `tracebench help` and `tracebench version`.
- A Docker image, and binaries for macOS, Linux and Windows with each release.
- An example project file in `examples/refund-store`.

### Changed

- The database moves to version 5 the first time this version opens it. Older versions can't open it after that, so keep a copy if you may go back.
- Pages load when they are needed, unchanged answers aren't sent again, and a run in progress asks only for its progress.
- Reads no longer wait for writes. SQLite runs with `synchronous=NORMAL`: a power cut can lose the last moments, but doesn't damage the database.
- The runs of a shared report open under its link, and close with it.

- `make dev` stops with an explanation when its port is taken or the API stops, instead of talking to another server. It follows `ADDR`.

### Fixed

- Opening or reloading a search of traces with only numbers, such as an order number, no longer loses the search.
- Trying another prompt from a step of an example works after you connect your plan or add an API key. A run now continues with the model it used, if you can still use it, instead of asking you to run the tests again.
- The owner of a team sees "Delete team" next to their name, with a confirmation, instead of a "Leave" that always failed.
- Deleting your account while a team was open deleted the team's data instead of yours. The personal model and trace key failed there too.
- Leaving a shared page for the projects no longer breaks the app.
- A team whose only owner deletes their account passes to its earliest member.
