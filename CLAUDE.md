# TraceBench

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the commands and where things are.

## Strict rule: no comments

NEVER write comments in this repository. It applies to every language and file: Go, TypeScript, JSX, CSS, HTML, shell, YAML, Dockerfiles, the Makefile and tests. It covers line comments, block comments, doc comments, TODOs and commented-out code.

- If code needs an explanation, rename things, split it or write a test that shows it. The why goes in the commit message.
- If you edit a file that has a comment, delete the comment.
- The only exceptions are the ones a tool reads: `//go:` directives, shebangs, `# shellcheck` directives and the version after the pinned SHA of a GitHub action (`# v7.0.1`).
- `make test` fails if it finds a comment. Never weaken `apps/api/comments_test.go` or `apps/web/src/comments.test.ts` to get around it.
