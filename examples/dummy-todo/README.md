# dummy-todo

A tiny Go CLI used as a sandbox for trying AiMessage: agent sessions, work
items, and reviews. It is not part of the AiMessage product, and nothing in the
root module builds or tests it. It has its own `go.mod` with no dependencies.

## Run it

```bash
cd examples/dummy-todo
go test ./...
go run . add "buy milk"
go run . add "ship the release"
go run . list
go run . done 1
```

Commands:

| Command | What it does |
| --- | --- |
| `add <text>` | Add a todo |
| `list` | Print the todos as numbered lines, `[x]` when done |
| `done <n>` | Mark todo `n` (1-based) as done |

## Important: the list is in memory only

Each run starts with an empty list and nothing is saved. So `go run . list` in
a second run shows nothing, even after an `add` in the first. This is on
purpose so the project stays small. Persisting the list is a good first change.

## First changes to try

- Persist the list to a JSON file. Take the path from an env var or flag, and
  use a temp dir in tests so nothing is left behind.
- Add a `remove <n>` command and a table test for it.
- Make `list` print `(no todos)` when the list is empty.
- Make `done` on an already-done item say so, rather than printing `done`.

## Layout

- `todo.go`: the `List` type and formatting, with no I/O.
- `main.go`: the CLI. `run` takes its arguments and writers, so tests drive it
  without starting a process.
- `todo_test.go`: table tests. They use no files, network or shared state.
