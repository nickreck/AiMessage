# Go hygiene

- `gofmt -l .` prints nothing, and `go vet` is clean on the changed packages. (The scripts check this too.)
- Errors are wrapped with context (`fmt.Errorf("saving todo: %w", err)`) and never dropped. When one must be ignored, log it with `slog.Warn` and say why in the message.
- No stray `fmt.Println`, `log.Println` or debug output in non-CLI code.
- Contexts are passed down and honoured. Goroutines have an owner that stops them and waits for them. No unbounded goroutine or channel growth.
- Exported names have a doc comment that starts with the name. Unexported code needs no comment: rename it instead.
- Store migrations are append-only: never edit or delete an entry, append a new one (for example `DROP TABLE IF EXISTS`).
- No new dependency unless the standard library cannot do the job.
- Run `go build ./...` and the tests of the packages changed. If Go files did not change, Go tests need no rerun.
