# Contributing to telesift

Thanks for helping. telesift is new, so this is the best time to shape it, and contributions of every size are welcome, including from people new to open source.

## Table of contents

- [Ground rules](#ground-rules)
- [Ways to contribute](#ways-to-contribute)
- [Development setup](#development-setup)
- [Project layout](#project-layout)
- [Making a change](#making-a-change)
- [Sign your commits (DCO)](#sign-your-commits-dco)
- [Pull request checklist](#pull-request-checklist)
- [Writing a scanner](#writing-a-scanner)
- [Getting help](#getting-help)

## Ground rules

- **When in doubt, count it as used.** A missed saving is fine. A silenced alert is not. Every scanner and every recommendation follows this rule.
- **Every recommendation needs evidence.** The tool must be able to say *why* something is safe to cut.
- **Discuss larger changes first.** Open an issue before starting work on a new feature or a design change, so effort isn't wasted.
- **Be kind.** We follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Ways to contribute

- **Write a scanner** for a dashboard tool, rule format, SLO format or query log we don't support yet. See [docs/writing-a-scanner.md](docs/writing-a-scanner.md) for a worked example.
- **Add to the test corpus** in `testdata/corpus/`. Real dashboards and rules with tricky PromQL make the tool safer.
- **Write an emitter** for another output format, for example Prometheus relabel configs or Fluent Bit filters.
- **Try to break it.** A case where telesift calls something unused when it isn't is the most valuable bug report we can get.
- **Improve the docs.** If something confused you, it will confuse the next person too.

Issues labelled `good first issue` are a good place to start.

## Development setup

You need:

- [Go](https://go.dev/dl/) 1.25 or later
- [golangci-lint](https://golangci-lint.run/welcome/install/) v2
- `make` (optional, but the commands below use it)

```bash
git clone https://github.com/Coder-s-OG-s/telesift.git
cd telesift
make check    # vet, lint, test and format check: the same as CI
make build    # builds bin/telesift
./bin/telesift version
```

Without `make`:

```bash
go build ./...
go vet ./...
go test -race ./...
golangci-lint run
```

## Project layout

[docs/architecture.md](docs/architecture.md) explains how the pieces fit together, how a scan flows through them, and where the code enforces the golden rule. Read it before writing a scanner, inventory or emitter.

```text
cmd/telesift/         CLI entry point
internal/cli/         Command definitions (cobra)
internal/report/      Scan report (text and JSON)
internal/version/     Build information
pkg/graph/            Usage graph: producers, consumers and the links between them
pkg/inventory/        Producer inventory interface (what exists)
pkg/scanner/          Consumer scanner interface (what is used)
pkg/recommend/        Turns the graph into recommendations
pkg/emit/             Emitter interface
pkg/emit/otelpolicy/  OpenTelemetry Telemetry Policy (OTEP 4738) emitter
testdata/corpus/      Shared test inputs for conformance tests
```

New scanners go in `pkg/scanner/<name>/`, new inventories in `pkg/inventory/<name>/` and new emitters in `pkg/emit/<name>/`.

## Making a change

1. Fork the repository and create a branch from `main`.
2. Make your change, with tests.
3. Run `make check`.
4. Commit with a sign-off (`git commit -s`) and a clear message.
5. Open a pull request and fill in the template.

We use [Conventional Commits](https://www.conventionalcommits.org/) style for commit messages and PR titles, for example:

```text
feat(scanner): add Grafana dashboard scanner
fix(graph): treat invalid regex matchers as used
docs: explain shadow mode
```

## Sign your commits (DCO)

Like other CNCF projects, telesift uses the [Developer Certificate of Origin](https://developercertificate.org/) (DCO). It is a simple statement that you wrote the code, or otherwise have the right to submit it under the project's license.

You agree to it by adding a `Signed-off-by` line to every commit. Git does this for you with `-s`:

```bash
git commit -s -m "feat(scanner): add Perses dashboard scanner"
```

This adds a line like:

```text
Signed-off-by: Your Name <you@example.com>
```

The name and email must match the commit author (`git config user.name` and `git config user.email`). The **DCO** check on every pull request fails if any commit is missing a matching sign-off. Dependabot can't sign off, so commits in pull requests it opens are skipped.

**Forgot to sign off?**

```bash
# Only the last commit
git commit --amend --no-edit -s

# Every commit on your branch
git rebase --signoff main

# Then update your pull request
git push --force-with-lease
```

## Pull request checklist

- [ ] Tests cover the change, and `make check` passes.
- [ ] Every commit is signed off.
- [ ] Public types and functions have doc comments.
- [ ] New scanners never mark something unused when they are unsure.
- [ ] User-facing changes are reflected in `README.md` or `docs/`.

A maintainer will review your pull request. Expect questions: they are about the code, never about you.

## Writing a scanner

[docs/writing-a-scanner.md](docs/writing-a-scanner.md) walks through a complete scanner, from the code to the corpus test and `telesift.yaml`. The short version:

A scanner implements `scanner.Scanner` from `pkg/scanner`:

```go
type Scanner interface {
    Name() string
    Scan(ctx context.Context) ([]graph.Consumer, error)
}
```

For each consumer it finds (a dashboard panel, a rule, an SLO, a logged query), it returns a `graph.Consumer` with one `graph.Ref` per piece of telemetry referenced.

Rules for scanners:

1. Prefix consumer IDs with the scanner name, for example `grafana:dashboard/abc/panel/4`.
2. If you can't resolve a metric name exactly (regex matchers, template variables), set `NamePattern` instead of guessing.
3. If you can't tell which labels a consumer reads, set `AllLabels: true`.
4. Add test inputs to `testdata/corpus/` and tests that check no used metric is missed.

## Getting help

Open a [GitHub issue](https://github.com/Coder-s-OG-s/telesift/issues) or start a discussion on your pull request. There are no silly questions.
