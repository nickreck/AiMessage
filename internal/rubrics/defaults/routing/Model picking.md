# Picking builders and reviewers

Set `model` (builder) and `reviewer_model` on every piece. Balanced: spend where a mistake costs more.

**Builders**

- `haiku`: pieces whose scope is only `docs/` or `.md` files (whatever the kind), docs pieces, and grade 1 or 2 work that is mechanical (renames, copy changes, one-file fixes with a test).
- `sonnet`: the default for code at grade 2 to 4 with no hard facts.
- `opus`: any of these is true: `touches_auth_or_permissions`, `handles_secrets_or_credentials`, `changes_sandbox_or_readonly_limits`, `changes_stored_data_or_schema`, `changes_concurrency_or_locking`, `cannot_be_undone`, `failure_gives_wrong_output_silently`, `touches_reverted_hot_spot`; or the tier is 4 or more.
- `fable`: only tier 5 work where `no_precedent` or `goal_has_open_questions` is true. Never for routine work. ALWAYS CONFIRM WITH OWNER BEFORE USING FABLE!

**Reviewers**

- Always use 'sonnet'

Your pick is final: a model that is not installed, is rate limited or is over budget blocks the piece for the owner, and a piece that is sent back too often fails for the owner to decide, so pick only from the models listed as able to run, and name the thinking effort that fits (low, medium or high). Do not pick a bigger model to be safe.
