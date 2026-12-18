# dummy-todo

A small Go command-line todo list, kept as an example of a self-contained app
in this repo. It is its own Go module (`dummytodo`, no dependencies), so the
root `go build ./...` and `go test ./...` do not touch it.

## Usage

```sh
go run . add buy milk
go run . list
go run . done 1
go run . rm 1
```

| Command         | What it does                          |
| --------------- | ------------------------------------- |
| `add <title…>`  | Add a todo. Words are joined with spaces. |
| `list`          | Print all todos, e.g. `1 [x] buy milk`. |
| `done <id>`     | Mark a todo as done.                  |
| `rm <id>`       | Remove a todo.                        |
| `help`          | Print usage.                          |

Exit codes: `0` on success, `1` when the todo id does not exist, `2` for a usage
error (missing or bad arguments, blank title, unknown command).

## Storage

Todos live in memory only. Each run starts with an empty list, so `list` in a
separate run shows nothing. That keeps the example small.

A good first change is to persist the list, for example as JSON in a file under
the user's config directory. The `todo` package is the place to do it.

## Layout

- `main.go`: argument parsing and output. `run(args, stdout, stderr)` is the
  testable entry point.
- `todo/`: the in-memory store and its rules (IDs, blank titles, not-found).

## Build and test

```sh
go build ./...
go vet ./...
go test -race -shuffle=on -count=2 ./...
gofmt -l .
```

To build a binary, run `go build -o dummytodo .`. Binaries are git-ignored and
must not be committed.
