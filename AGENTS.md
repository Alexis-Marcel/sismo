# AGENTS.md

- Go, one module. Checks: `go build ./... && go vet ./... && go test -race ./...`, `gofmt -l .` prints nothing.
- `internal/model` is the contract between packages: change it only on purpose.
- CGO stays off (`CGO_ENABLED=0`): SQLite is `modernc.org/sqlite`.
- English everywhere. No personal data, no credentials. Tests need no network: sources are read
  from fixtures in `testdata/`; tests that need the network or a model are `*_live_test.go` and
  skip unless `SISMO_LIVE=1`.
- Commits: Conventional Commits, short, present tense. No mention of an AI tool.
