# Contributing

You need Go 1.27+, Node 24+ and pnpm.

```sh
pnpm install
make dev     # API on :4680, web page with hot reload on :4681
make test    # Go and web checks
make build   # one binary with everything, in bin/tracebench
make smoke   # runs the example project file with that binary
```

`make dev` stops if port 4680 is taken. Use another one with `ADDR=127.0.0.1:4690 make dev`. It keeps its data in `tracebench.db`; set `DB_PATH` to try something without touching it.

To try GitHub accounts, [create an OAuth app](https://github.com/settings/applications/new) with homepage `http://localhost:4681` and callback `http://localhost:4681/auth/callback`. Copy `.env.example` to `.env`, fill it in (`SECRET_KEY` comes from `openssl rand -hex 32`; leave `MODEL` empty, since each person adds their own key) and run `make dev`.

## Where things are

- `apps/api`: the Go server. `internal/agent` runs the tests, `internal/store` is the database, `internal/otlp` reads traces, `internal/api` is the HTTP API and `internal/cli` the terminal commands.
- `apps/web`: the React app. Its texts are written in English and translated in `src/es.ts`; the compiler rejects one without a translation.
  - `src/data` is all the state that comes from the server, with TanStack Query. Pages use its hooks and never call `api` or write a query key. A new write goes there too, and `sync.ts` says what it refreshes. State of the page, such as a draft or a filter, stays in the page or the address.
- `examples`: a small external agent, and a project file for `tracebench test`.

## Before opening a pull request

- Run `make test`. A bug fix comes with a test that failed before it.
- Existing databases must keep working: a change to the schema needs a migration in `internal/store`.
- Never add comments to the code. `make test` fails if there is one. Use clear names and tests instead, and explain the why in the commit message.
- Keep it small. Prefer plain code over a new dependency or setting.
- Add a line to `CHANGELOG.md` if people using TraceBench will notice the change.
- Never commit a database, its `.key` file or real traces.

Report security problems privately, as [SECURITY.md](SECURITY.md) explains.

## Releases

Move the entries in `CHANGELOG.md` under the new version and push a tag such as `v0.1.0`. The release workflow runs the tests, builds the binaries and publishes them with their checksums.

## Deploys

Every push to `main` deploys to [tracebench.hectortorrez.com](https://tracebench.hectortorrez.com) once its tests pass. CI publishes the image it tested as `ghcr.io/hectortorrez/tracebench`, tagged with the commit and as `latest`, reaches Dokploy over Tailscale and waits until production runs that commit.

To go back to an earlier version, set the image of the app in Dokploy to the tag of that commit and deploy. Set it to `latest` again afterwards.
