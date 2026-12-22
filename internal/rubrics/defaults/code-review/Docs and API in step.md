# Docs and API in step

- When behaviour changes, the page in `docs/` that describes it changes in the same commit. Flag a doc that now says something false.
- When API types change, `api/openapi.json` is regenerated with `go run ./cmd/guild api-schema` (a script checks this).
- Command-line help (`internal/cli/cli.go`) and `docs/command-line.md` list exactly the forms the parser accepts, no more and no fewer.
- New settings appear in `docs/settings.md` with type, default and effect, and are validated when saved.
- A removed setting or key still loads from an old config. Flag any change that would make an existing config fail.
- Pull request body: what changed and why, how it was checked, what was not checked. No placeholder text.
