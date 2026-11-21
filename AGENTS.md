# Working on this repository

This is a long-lived fork of Resin. Read `doc/ext-design.md` before changing anything;
it records every agreed decision for the fork's extensions.

## Rules
- Put new code under `internal/ext/`, `cmd/resin/ctl*.go` and `webui/src/features/ext*/`.
- Keep changes to upstream files minimal (hook calls or injected interfaces) and record
  each one in `PATCHES.md` in the same change.
- Extension tables live in `state.db`. Each extension module has its own migration directory
  and version table (`ext_schema_migrations` for extstate, `ext_ipquality_schema_migrations`,
  `ext_pinport_schema_migrations`); see doc/ext-design.md section 2. Never add files to
  `internal/state/migrations/state` or `internal/state/migrations/cache`.
- Do not add Go module dependencies: tests run with `GOPROXY=off`.
- Tests must not reach the internet. Use `testdata/` samples and `httptest` servers.

## Verifying
Run verification only through the script; plain `go test` fails on this host because
the sandbox blocks loopback ports:

    bash scripts/af-verify.sh go [packages...]   # gofmt (changed files), go vet, go test
    bash scripts/af-verify.sh web                # eslint (changed files), webui build
    bash scripts/af-verify.sh full

Upstream already has 3 unformatted Go files and 5 eslint errors; do not fix them unless
your task asks for it.

## Never
- Never touch the live Resin at `/opt/resin` or ports 127.0.0.1:2260/2261.
- Never read or use `snapshot-*/.env.live-reference`; never commit `snapshot-*/`.
