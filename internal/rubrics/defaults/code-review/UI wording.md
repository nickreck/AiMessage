# UI wording and audience

The app has one view and two audiences: engineers (key hints shown) and domain experts (every key hint hidden, every key still works).

- Key hints appear only through the shared helpers: `model.tip`, the hint bar and the palette's hint column. Flag any string that prints a key itself.
- Wording is plain enough for a domain expert. Technical detail belongs where engineers look for it (details, logs, docs), not in the main text.
- Don't add a second view or a second place to keep in step. Commissions and errands share one list and one New menu.
- New state properties get a one-line doc comment in the style of the existing ones.
- The change was checked as an engineer and as a domain expert (the pull request body says which). If it was not, say so as a finding.
- Swift: `swift build && swift test` in `apps/mac` (with `DEVELOPER_DIR` set) pass.
