# Contributing

Thanks for helping. Every issue lists what has to be true for the work to be accepted.

1. Comment on the issue, or apply through Drips Wave if it carries the Wave label.
2. Wait to be assigned, then fork the repository and make a branch.
3. Keep the pull request to one issue and add tests for what you change.
4. Run the checks below. CI runs the same ones.
5. Open the pull request and link the issue with `Closes #123`.

## Setup

Install [Go](https://go.dev/dl/) 1.26 or newer and PostgreSQL 15 or newer.

## Checks

```bash
gofmt -l .
go vet ./...
TEST_DATABASE_URL=postgres://localhost/levykeep_test go test -race ./...  # needs an empty database
```

## Style

- Wrap errors with what was being attempted: `fmt.Errorf("read cursor: %w", err)`.
- Log with `slog`.
- Keep token amounts as decimal strings or `numeric`. They do not fit in a 64-bit integer.
- Commit messages use `type(scope): description`, for example `feat(api): add event filters`.

If a change touches more than one Levykeep repository, open one pull request in each. Contract changes are merged and deployed first.
