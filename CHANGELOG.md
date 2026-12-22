# Changelog

Notable changes to TraceBench. Versions follow [Semantic Versioning](https://semver.org).

## Unreleased

### Added

- `tracebench test` runs the tests of project files kept in git, without a server. It has exit codes for CI, a baseline, and results as text, JSON or JUnit.
- `tracebench export` and `tracebench import` move projects between a running server and files.
- `tracebench help` and `tracebench version`.
- A Docker image, and binaries for macOS, Linux and Windows with each release.
- An example project file in `examples/refund-store`.

### Changed

- `make dev` stops with an explanation when its port is taken or the API stops, instead of talking to another server. It follows `ADDR`.
