# dummy-todo

A throwaway todo CLI used as a playground. It is a standalone Go module with
no dependencies, so the root `go build ./...` and `go test ./...` ignore it.

## Usage

```sh
go run . add Buy milk
go run . list
go run . done 1
go run . help
```

Commands:

- `add <title...>` adds a todo and prints its ID.
- `list` prints every todo as `[ ] ID title`, or `[x] ID title` once done.
- `done <id>` marks a todo as done.

Exit codes: `0` on success, `1` when a command fails (for example an unknown
ID), and `2` for bad arguments or an unknown command.

## The list is in memory only

This is deliberate. Nothing is saved to disk, so each run starts with an empty
list. Running `list` in a separate invocation shows nothing, even right after
an `add`.

Good first change to try: add persistence, for example by saving the items to
a JSON file and loading them when the store is created.

## Tests

```sh
go test ./...
go test -race -shuffle=on -count=2 ./...
```

The tests are hermetic. They use no files, network access or environment
variables, and each test builds its own store.
