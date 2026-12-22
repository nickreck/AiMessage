# Design and simplicity

Judge the change as a maintainer who wants less code, not more.

- **Less code is better than more.** If the same result is reachable by deleting or reusing code, ask for that. Flag new helpers, options and layers nothing needs yet.
- **DRY.** Flag copied logic and near-duplicate functions, and name the existing function or type to reuse. Don't ask for an abstraction on the strength of two similar lines.
- **Strategy for clients.** Interchangeable clients, providers, agents or backends sit behind a small interface with one implementation each. A `switch` or `if` chain on a kind, name or type that picks behaviour is a defect: add an implementation, not a branch.
- **Dependency injection.** Collaborators (clients, clocks, file systems, stores, runners) come in through a constructor or parameter. No package-level mutable state, no singletons, no reaching for the environment inside logic. New package-level state needs a reset function tests can call.
- **If it is not testable, it is not good code.** Every new behaviour has a test that would fail without it. Logic that can only be tested by running the whole program should be split so the logic can be tested alone.
- **Comments are a smell.** A comment that says what code does means a name is wrong or a function should be extracted: ask for a rename or an extraction instead. Allowed: doc comments on exported identifiers, and a one-line comment saying why something surprising is done. Flag commented-out code.
- **Efficient algorithms.** Name the complexity of every loop over data the change adds. Nested loops over the same or related collections (O(n^2) or worse), repeated linear searches in a loop, and queries inside a loop are blockers when a map, set, sort or index fixes them. Unbounded growth (a cache or slice that is never trimmed) is at least major.
- **Simplicity.** Early returns over nesting. Small functions with one job. No speculative options, flags or configuration. Errors handled where the caller can act on them.

Report each finding with the file and line, the principle it breaks, and the smaller or clearer version.
