# Contributing to RingMesh

Thanks for your interest! This project is a toolkit plus a demo service, so
contributions of every size are useful - from typo fixes to new hashers.

## Development setup

```bash
git clone https://github.com/arnavsharma990/consistent-hash-ring.git
cd consistent-hash-ring
go version          # 1.23 or newer
make test           # unit tests
make race           # full suite under the race detector
make run            # server + dashboard on :8080
```

There are no external dependencies and no build step for the dashboard -
editing `web/` files is enough, then reload the page (the Go server embeds
them, so restart `ringd` after changes when running through Go).

## Useful targets

| Target | What it does |
| --- | --- |
| `make fmt` | Format all Go code |
| `make vet` | `go vet ./...` |
| `make lint` | vet + gofmt check + JS syntax check |
| `make test` | Unit tests |
| `make race` | Race-detector suite |
| `make fuzz` | 10 s per fuzz target |
| `make bench` | Benchmarks with allocation reporting |
| `make cover` | HTML coverage report |
| `make build` | Build `bin/ringd` and `bin/ringctl` |
| `make docker` | Build the container image |

## Ground rules

1. **Zero dependencies.** Do not add modules to `go.mod` - the standard
   library is a feature of this project.
2. **Race-clean.** Every change must pass `go test -race ./...`.
3. **Test behavior, not implementation.** New ring logic needs tests for
   ordering, wrap-around, weights and concurrency where relevant.
4. **Document exported API.** Every exported identifier has a doc comment;
   keep `docs/` in sync when semantics change.
5. **Keep the demo honest.** The browser simulation mirrors the Go ring;
   if you change placement, update both or note the divergence.

## Adding a hasher

1. Implement `ring.Hasher` (`Sum64`, `Name`) in `hash.go`.
2. Register the name in `hasherByName` so snapshots restore it.
3. Add a known-value test and include it in the spread test.
4. Mention it in the README hasher table.

## Pull requests

- Branch from `main`, keep commits focused.
- Use conventional-ish commit messages: `feat:`, `fix:`, `docs:`, `test:`,
  `refactor:`, `perf:`, `chore:`.
- Describe *what changed and why*, and how you tested it.
- CI must be green: formatting, vet, race tests, build, dashboard syntax.

## Reporting bugs

Open an issue with the bug report template: what you expected, what happened,
a minimal reproduction, and your Go version / OS. For routing bugs include the
node set, replicas, hasher and key.

## Code of conduct

Participation is governed by [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
