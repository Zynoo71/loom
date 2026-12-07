# Loom

Read [`doc/api.md`](doc/api.md) before changing HTTP endpoints or payloads; its endpoint table is checked against the route table by tests.

Conventions:

- Names carry the meaning; comments are the last resort. Before writing a comment, rename or extract a named function or constant; comment only what a name cannot say (why, or an undocumented external fact).
- `make test` must pass before every commit (`gofmt`, `go vet`, `staticcheck`, Go tests, Swift build and tests). It includes a comment-line budget that only goes down (`TestCommentLinesStayWithinBudget`).
- Branch from `main` as `type/short-description`; commit messages are English, `type(scope): the behaviour after the change`.
