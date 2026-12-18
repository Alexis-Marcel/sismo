# Contributing to sismo

Thank you for helping. Fixes and small improvements are welcome as pull requests; for anything
larger (a new source, a new tool, a change of the clustering), open an issue first to agree on it.

## Build and test

Go 1.25, no cgo. Tests need no network and no model: the sources read fixtures in `testdata/`.

```sh
go build ./... && go vet ./... && go test -race ./...
test -z "$(gofmt -l .)"                 # gofmt prints nothing
go test ./e2e                           # end to end against fake sources
SISMO_LIVE=1 go test ./...              # the live tests too (network, a model): optional
docker build -t sismo:dev .
```

CI runs the same on every pull request, plus the image build and `docker compose config` on
`deploy/compose.yaml`.

## Conventions

- **Conventional Commits.** Pull requests are squash-merged and their title becomes the commit:
  `feat(source): …`, `fix(cluster): …`, `docs: …`, `!` for a breaking change.
- **A change comes with its test**, and keeps `go vet` and `gofmt` clean.
- **English** in code, comments, commits and docs. The page's texts are in French and English:
  add both.
- **Read the package's doc comment** before changing it; `internal/model` is the contract between
  packages: change it only with a reason stated in the pull request.
- **Small and standard.** Prefer the standard library; a new dependency needs a reason, and a
  permissive licence (MIT, BSD, Apache-2.0).
- **No personal data or secrets** in code, tests, fixtures or docs: use `example.org`, the
  documentation addresses `192.0.2.x`, and names like "Sam".
- **Feeds.** A feed added to the built-in list publishes headlines and links in its RSS/Atom feed
  for anyone to read; give its country, language and topics.

## License

By contributing you agree that your contribution is licensed under the project's
[license](LICENSE).
