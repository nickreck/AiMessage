# Dummy project

A tiny, self-contained Go project for trying out AiMessage. It exists so you
can point a session at something small and see how sessions, work items,
plans and agents behave without touching the real codebase.

It has no dependencies and its own `go.mod` (module `dummyproject`), so the
repo's root `go build ./...` and `go test ./...` skip it.

## What is in it

- `todo.go` — an in-memory todo `List` (`Add`, `Complete`, `Items`, `Open`) and
  a `Greeting` helper.
- `main.go` — a small CLI wrapping those functions.
- `todo_test.go` — three isolated unit tests.

The list lives in memory only, so `list` after `add` in a separate run shows
nothing. That is deliberate: it keeps the project tiny, and it is an easy first
change to make.

## Run it

```sh
cd examples/dummy-project
go build ./...
go test ./...
go run . greet Ada
go run . add buy milk
go run . list
```

Commands: `greet [name]`, `add <title>`, `complete <id>`, `list`.

## Try AiMessage on it

Open this directory as a project in AiMessage, then try prompts like these:

1. **Add a feature.** "Add a `delete <id>` command to the todo CLI, with a test."
2. **Test first.** "Write a failing test that `Open` excludes completed items after a reset, then make it pass."
3. **Find and fix the known bug.** "Look for TODOs in this project and fix the one you find." (Hint: `Greeting("")` returns `Hello, !`; it should say `Hello, world!`.)
4. **Plan a refactor.** "Plan how to persist the list to a JSON file in a temp directory. Don't write code yet."
5. **Explain the code.** "Walk me through how `run` dispatches commands and where the error paths are."

Things to watch while you do this: the session's permission mode, how a plan
is proposed and reviewed before changes land, and how the work item moves
through its states.
