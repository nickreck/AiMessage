# The factory: grading, slicing and routing

Guild works the way a craft guild does: the work is planned before it is started, split into pieces small enough to do well, made by one builder each, and reviewed before it is accepted. This page is the technical side of that.

Guild treats a commission as a small software factory. A **master** (a read-only Claude agent, the manager of [structured work](work.md)) investigates and writes the plan, then **grades** it and **slices** it into pieces. Plain code, with no model and no network, then **routes** each piece to the cheapest builder that fits it. You see an estimated cost range before you approve.

This page is the reference for that part: the pipeline, the fact rubric, the grading formula, the tier derivation, how a builder is chosen, the independent review of every piece, what happens when a builder cannot finish, the configuration, the API and the ledger entries. It covers the graph, grading, routing, estimates and a selectable master, and the [execution engine](#execution-parallel-builders): parallel builders, one per piece, merged into one integration branch and delivered as one pull request.

## The pipeline

intake, plan, **grade**, **slice**, **route**, build, verify, deliver.

1. The master investigates and keeps a versioned plan, as in [structured work](work.md).
2. When the plan is stable it calls the manager tool `submit_plan_graph` with the **plan graph**: pieces, each with a yes or no answer to every fact of the rubric below.
3. Code validates the graph (it returns every problem at once), grades every piece and the plan, routes every piece, stores the graph against the plan version and writes the ledger. The master never picks models.
4. The master calls `submit_plan`. The approval request carries the [forecast](#forecasts) cost range, the estimated time and the plan grade.

A graph is **required**: `submit_plan` is refused until a graph exists for the current plan version ("grade and slice first; a small change is one piece"). The single worker, which runs on `work_worker_model` and `work_worker_effort`, remains only for work that was already in flight, and for work items from before the graph was required.

## Pieces

The Mac app calls a piece a **errand** everywhere (the Errands section of the request page, "2 of 4 errands"); the API, the CLI and this page keep the name piece.

Each piece of the graph has:

| Field | Meaning |
|---|---|
| `id`, `title` | A short unique id other pieces use in `depends_on`; a one-line title. |
| `kind` | `ui`, `backend`, `refactor`, `test`, `docs`, `investigation`, `infra` or `other`. |
| `repo` | Optional, for a commission [across several projects](work.md#several-projects): the name of the project the piece changes, as `get_work_state` lists it (a folder path is not accepted). Left out (or naming the main project) it is the main one, stored as `""` in the graph and in `work_pieces.repo`. |
| `scope` | The paths the piece may touch, relative to its project: path prefixes or globs (`internal/store/**`, `apps/mac/Sources/Guild/Rail.swift`). |
| `acceptance` | Criteria the builder can verify itself. At least one. |
| `depends_on` | Ids of pieces that must be merged first. Must be a DAG. |
| `facts` | The answer to **every** fact of the [rubric](#the-rubric): `{fact_id: {yes, evidence}}`. A `yes` needs evidence (a path or a sentence). |
| `review` | Optional list of requirements for the piece's [reviewer](#review), beyond the shipped review rubric. |
| `skills` | Optional list of [skill](skills.md#skills-in-a-plan) ids the piece's builder needs, from the skills its project allows (an enum in the tool schema). |
| `model` | Optional builder model the master chooses (`haiku`, `sonnet`, `opus` or `fable`), used when no routing script chose one. It is final (see [choosing the builder](#choosing-the-builder)). |
| `reviewer_model` | Optional model of the piece's [reviewer](#review), one of the same four. Code uses it when that model is installed and priced, else the built-in reviewer (sonnet, medium effort). |
| `rationale` | Optional one-liner for the owner. It never changes a grade. |

The stored graph also carries `script_facts` and `script_route` on each piece: what your [estimating and routing scripts](#estimating-and-routing-scripts) said when the graph was submitted. The daemon fills them; whatever a master puts there is overwritten.

The master gives no risk, context or holistic grade: risk and context are [derived](#grading) from the facts, and the grade is computed. A graph stored before the fact rubric (`rubric_version` 0) keeps the grades it was given and is never regraded; a revised graph must use the new form.

### Validation

`submit_plan_graph` rejects the graph, stores nothing and returns every problem when:

- there are no pieces, or more than 40;
- an id is empty, has a space or comma, or is used twice;
- a title is empty, or `kind` is not one of the values above;
- `acceptance` is empty or has an empty criterion;
- `scope` is empty (only an `investigation` may touch no paths) or has an empty entry;
- a fact is left unanswered, is not a fact of the rubric, or is answered yes without evidence (every gap is listed at once);
- a skill is not in the library, is not allowed for the project, or is listed twice in a piece;
- `repo` names a project the commission does not change;
- a dependency names an unknown piece, the piece itself, or the same piece twice, or the dependencies form a cycle (the cycle is named);
- two pieces of the same project **not ordered by dependency** (neither depends on the other, directly or through others) have overlapping scopes. The same path in two projects is two different files, so pieces of different projects never conflict;
- a revised graph moves a piece that already started to another project.

Scope overlap: a path whose last part is not a file name or a wildcard covers its whole subtree, so `internal/store` is `internal/store/**`. `*` matches within one folder, `**` across folders. A file name (a last part with an extension) is that file only. Two entries overlap when some path can match both; when both have wildcards in the same position the check errs toward overlap. An empty entry, `.` and `**` are the whole repository.

## The rubric

A piece is graded on **categories**. Each category has an ordered list of yes or no **facts**, each with a level from 2 to 5. The master answers every fact; it never picks a number. `rubric_version` is 2. Everything below, the categories, facts, weights, floors, the risk and context rules and the facts code sets, is the **grading rubric**, a setting (`work_grading_rubric`) that can change without a new build; `null` is the shipped rubric, which is exactly the one described in the tables. See [Rubrics are settings](#rubrics-are-settings).

| Category | Plain name in the app | Facts (level) |
|---|---|---|
| `ambiguity` | How unclear | `small_choices_only` (2), `details_need_judgement` (3), `design_choices_remain` (4), `goal_has_open_questions` (5) |
| `blast_radius` | How much it touches | `several_files` (2), `touches_shared_code` (3), `spans_layers` (4), `cross_cutting` (5) |
| `security` | Security | `handles_untrusted_input` (3), `touches_auth_or_permissions` (4), `handles_secrets_or_credentials` (5), `changes_sandbox_or_readonly_limits` (5) |
| `external_impact` | Outside effects | `changes_public_api_or_cli` (3), `calls_network_or_third_party` (3), `changes_stored_data_or_schema` (4), `irreversible_or_publishes_outside` (5) |
| `cost` | Cost | `uses_paid_api_or_tokens` (3), `changes_billing_budget_or_pricing` (4), `unbounded_spend_possible` (5) |
| `latency` | Speed | `on_hot_path` (3), `adds_blocking_io_or_wait` (3), `changes_concurrency_or_locking` (4), `timing_sensitive` (4) |
| `novelty` | How new | `variation_of_existing_pattern` (2), `combines_patterns_newly` (3), `new_mechanism` (4), `no_precedent` (5) |
| `verifiability` | How hard to check | `needs_new_tests` (2), `needs_harness_or_fixtures` (3), `needs_real_processes_timing_or_network` (4), `only_manual_or_judgement` (5) |

The master's prompt and the `submit_plan_graph` tool schema are generated from the request's rubric (see below), so they cannot drift from the code. `GET /v1/work/routing` returns the rubric in force and the shipped one.

A category scores the **highest level among its facts that are yes**, and 1 when none is.

### Facts set by code

Code adds facts that can only **raise** a score; each records `set_by: "code"` and its reason. Which fact each one sets is `code_facts` in the grading rubric (an empty id turns it off), with its threshold. Shipped:

- `several_files`: the scope has more than one entry, or is a folder or a glob.
- `touches_shared_code`: 3 or more pieces depend on this one (`shared_code_dependents`).
- `spans_layers`: the scope covers 3 or more areas (`layer_areas`; an area is the first two path segments).
- `cross_cutting`: the scope is the whole repository, or covers 5 or more areas (`cross_cutting_areas`).
- **Skills**: a piece that lists a [skill](skills.md#skills-in-a-plan) gets the facts in the skill's `risk` set to yes, with the reason `uses skill <name>`. Only facts of the request's own (snapshotted) grading rubric count; the others are ignored and logged once. A plan whose pieces use a skill that is not read-only is a `risky` decision for the autonomy policy: the owner approves the plan with the line "This plan gives builders access to: ..." (`data.skills`).
- **Sensitive paths**: a scope entry that reaches a glob of `work_sensitive_paths` sets the fact beside it. The shipped paths are `**/auth/**` and `**/*token*` (`touches_auth_or_permissions`), `**/*secret*` and `**/*credential*` (`handles_secrets_or_credentials`), `internal/readonly/**` (`changes_sandbox_or_readonly_limits`), `internal/store/schema.go` (`changes_stored_data_or_schema`), `api/openapi.json` (`changes_public_api_or_cli`), `.github/workflows/**` (`irreversible_or_publishes_outside`) and `internal/pricing/**` (`changes_billing_budget_or_pricing`). Edit them in Settings, Routing, or with the setting; each fact must exist in the grading rubric. While the setting is `null`, the shipped paths that name a fact the rubric does not have are left out. In a commission across several projects, a piece is checked against the sensitive paths recorded for its own project.

## Grading

The grade of a piece is deterministic: the same facts always give the same grade.

1. The **mean** is the weighted mean of the category scores, each category counting its `weight` (they need not sum to one, they are normalized). Shipped weights: ambiguity 0.20, blast_radius 0.15, security 0.15, external_impact 0.10, cost 0.05, latency 0.05, novelty 0.15, verifiability 0.15.
2. The **computed grade** is the mean rounded to the nearest whole number (halves round up), 1 to 5.
3. The **floor** is the largest `grade` among the `floors` whose category scores `at_least` or more. Shipped: 4 when `security` or `external_impact` scores 5, and 3 when either scores 4. The **final grade** is the larger of the computed grade and the floor.
4. **Risk** is derived from the `risk` rules: `high` when a `high` rule is met, else `medium` when a `medium` rule is met, else `low`. Shipped: high when security or external impact is 4 or more, or the blast radius is 5; medium when any of the three is 3 or more. **Context** is derived from the `context` rules: `large` when a `large` rule is met (a category at least a level, or the scope has more than `scope_entries_over` entries), else `medium` by the `medium` rule, else `small`. Shipped: large when the blast radius is 4 or more or the scope has more than 8 entries; medium when the radius is 3 or the scope has more than 3 entries.

`grade_detail` shows how it was reached: `{mean, computed, floor, final, categories: [{id, score, yes, code}], facts: [{id, category, level, set_by, evidence?, reason?}], risk, context}`. The Mac app shows the category scores, the facts that were yes and who set them.

The **plan grade** is the highest piece grade, plus one (capped at 5) when the plan has more than 6 pieces or any piece depends on 3 or more others. The reasons are recorded.

## Your rubric files

On top of the structured rubrics you can write rubrics of your own: plain files, zero, one or many, grouped by what they are for. Each **use** holds any number of markdown files (`.md`, free text with no fixed format) and Python scripts (`.py`):

| Use (folder) | Markdown | Python scripts |
|---|---|---|
| **Code review** (`code-review`) | Builders follow it and the reviewer judges it: one required review item for each file with text (`rubric_<id>`, "Meets the rubric ..."). A fail asks for changes like any required item. | Checks code runs on a finished branch (see below). Exit code 0 passes; a failure asks for changes. |
| **Estimating cost and time** (`estimating`) | Guidance the master reads when it answers the grading facts of each piece ("# The owner's estimating guidance" in its prompt). Code still computes the grade, cost and time. | Run when the master submits the graph; each reports grading facts per piece, which only ever raise a grade (and so the cost and time). |
| **Picking builders and reviewers** (`routing`) | Guides the master reads when it sets each piece's `model` (builder) and `reviewer_model`. | Run when the master submits the graph; each prints, per piece, `{"builder", "effort", "reviewer", "reviewer_effort"}` (every key optional; models are `haiku`, `sonnet`, `opus` or `fable`, efforts `low` to `max`), ahead of the master's choice. The choice is final: a builder that cannot run, or none, blocks the piece for you. |

Files: `$GUILD_HOME/rubrics/<use>/<name>.md` and `<name>.py`. The files are the source of truth: the file name is the rubric's name, there is no description, every file applies to every project, and a file you add in Finder counts like one added in the app. A name is 1 to 80 characters, does not start with a dot and has no slash or control character; names are unique per use and kind, ignoring case. Limits: 64 KB of markdown, 256 KB per script, UTF-8 text. Other files and folders in a use folder are ignored (so is a file over the limit). Writes are atomic (a temporary file renamed into place). Scripts are standalone: they are not attached to a markdown file.

**Create, edit, delete**: Settings, Rubrics (one section per use, with an editor and drag and drop of `.md` and `.py` files); the setup wizard's Rubrics step; Finder; or the API:

- `GET /v1/rubrics`: `{uses: [{id, title, files: [{file, name, kind, content, modified_at, default, disabled}]}]}`, files sorted by name ignoring case, markdown first. `kind` is `markdown` or `python`; `default` is true for a rubric that ships with Guild and `disabled` for one that is switched off.
- `POST /v1/rubrics/{use}` `{file, content}`: add a file. `file` ends in `.md` (or `.markdown`) or `.py`; the file is stored with `.md` or `.py`. A taken name becomes "<name> 2", "<name> 3" and so on. The reply is the stored file.
- `PUT /v1/rubrics/{use}/{file}` `{file?, content}`: save, and rename when `file` differs. A rename cannot change between markdown and Python. `409` when the new name is taken, `404` when the file is missing.
- `DELETE /v1/rubrics/{use}/{file}`.
- `PUT /v1/rubrics/{use}/{file}/enabled` `{enabled}`: switch a rubric on or off, one of yours or one that ships. `404` when there is no such rubric.

Invalid input is a `400` with a plain sentence; an unknown use is a `404`. Escape the file name in the path (spaces and other characters round-trip). The app reads a dropped file itself and sends its text, so the daemon never reads a path you name. 

**Rubrics that ship with Guild.** Guild ships a starting set (ten code review rubrics, three for estimating and two for picking builders and reviewers: the ones the owner uses) inside the program. They apply to every project like your own files, and each can be switched off and on (Settings, Rubrics, or the `enabled` call above) to try combinations; the choice is kept in `$GUILD_HOME/rubrics/.disabled.json` as a list of `use/file` and applies to your own files too. A shipped rubric cannot be edited or removed (`400`): add a file of the same name of your own to replace it (removing yours brings the shipped one back), or switch it off. With `GUILD_NO_DEFAULT_RUBRICS` set Guild ships none, which is what the tests of everything but the rubrics do.

**A request keeps its copy.** When a work item is created it records every rubric that is on, of every use, with text: the code-review markdown in `library`, the estimating markdown in `estimating`, the routing markdown in `routing_guides`, and the scripts in `review_scripts`, `estimating_scripts` and `routing_scripts` of its rubric record (each document or script named by a unique slug of its file name). Editing or deleting a file changes only requests made afterwards; the work detail says when a request runs older rules. A request created before rubrics were files per use keeps what it recorded then (library rubrics with their own checks, and a routing guide), with the same prompts, checks and hash.

**How a check runs.** Code-review scripts run as checks named `review/<name>` (the checks of an older request's library rubrics keep their names, `<rubric>/<check>`). When a builder reports a piece done (and again for the whole integrated change), the daemon first saves the builder's uncommitted work, checks the branch out into a throwaway detached worktree, and runs every check there with `python3`, from the top folder, with `GUILD_BRANCH` and `GUILD_BASE` set and the daemon's own `GUILD_*` variables removed. Exit code 0 passes. A check that cannot run (no `python3`, no checkout, more than 10 minutes) fails with the reason, so nothing passes unchecked. The end of the output (4 KB) is kept. The results are written to the ledger (`checks_run`) before the reviewer is asked, so the request carries them and a restart does not run them twice for the same round. Builders and reviewers are told the names of the checks.

**A failed check decides.** If any check failed, the verdict is `changes_requested` whatever the reviewer found, and the master is shown which checks failed with their output, so it can send the same builder back with the exact failure. Scripts run on your Mac with your permissions, not in the reviewer's sandbox, and they read a branch an agent wrote. A script is code you wrote: keep it to reading and testing, and do not give it anything you would not run yourself.

### Estimating and routing scripts

Your estimating and routing scripts run **once, when the master submits a graph** (`submit_plan_graph`), from the request's own copy and in file-name order; never when the graph is viewed or routed again. What they said is stored on the graph's pieces (`script_facts`, `script_route`), so grading and routing stay repeatable. Each runs with `python3` through the same runner as the checks, in a fresh empty folder that is removed afterwards, with the daemon's `GUILD_*` variables removed, for at most 2 minutes. It reads a JSON document on stdin and prints JSON on stdout (nothing at all means it has nothing to say). Like the checks, they run on your Mac with your permissions: keep them to reading. `repo` is the path of the request's repository, so a script may read it.

**Estimating scripts** run before grading. stdin: `{"repo": "/path/to/repo", "facts": [{"id", "category", "question", "level"}], "pieces": [{"id", "title", "kind", "scope", "depends_on"}]}`, every fact of the request's grading rubric and every piece. stdout: the facts that are true per piece, `{"api": ["new_mechanism", "on_hot_path"]}`. Each is graded like a [fact set by code](#facts-set-by-code), with the reason `script <name>`: it only ever raises the piece's grade, and so its cost and time. A fact two scripts set keeps the first script's reason.

```python
import json, sys
graph = json.load(sys.stdin)
out = {p["id"]: ["handles_secrets_or_credentials"] for p in graph["pieces"] if any("vault" in s for s in p["scope"])}
print(json.dumps(out))
```

**Routing scripts** run after grading. stdin: `{"repo", "models": ["haiku", "sonnet", "opus", "fable"], "pieces": [{"id", "title", "kind", "scope", "depends_on", "grade", "tier", "risk", "context", "facts"}]}`, where `facts` are the ids of the piece's true facts. stdout: `{"api": {"builder": "opus", "effort": "high", "reviewer": "sonnet", "reviewer_effort": "medium"}}`, every key optional (efforts are `low`, `medium`, `high`, `xhigh` or `max`; leaving one out means the tool's default, or the built-in medium for a reviewer). `models` are the ones that can run now. Per field, the first script by file name that names a model wins, and its effort comes with it. The builder [is final](#choosing-the-builder) and beats the master's `model`; the reviewer beats the master's `reviewer_model` (see [Review](#review)).

**A script that fails is left out.** A script that exits non-zero, runs out of time, prints something that is not the JSON above, names a piece, fact or model the graph or rubric does not have, or prints more than 64 KB is dropped whole (none of its output counts), and so is one that cannot run because `python3` is missing. The graph is still graded, routed and stored without it. You get a `script_failed` entry ("Your estimating script <name> failed") with the reason and the end of its output, and the master's `submit_plan_graph` reply says which scripts were left out (`failed_scripts`, and its `note`).

**From the old settings.** Before rubrics were files per use, Settings had a rubric library (`rubric_library`, with files in `$GUILD_HOME/rubrics/<id>`), a separate routing guide (`work_routing_guide`) and forms for the structured rubrics. The first daemon start of a version with rubric files migrates them once, before it serves anything:

1. Each old rubric folder moves to `$GUILD_HOME/rubrics/.backup-<UTC time>/<id>`, and the settings it clears are written to `settings.json` in that folder.
2. Each library rubric's markdown becomes `code-review/<name>.md`, and each of its checks `code-review/<name> - <check>.py`. The routing guide becomes `routing/Routing guide.md`.
3. `rubric_library`, `work_routing_guide`, `work_grading_rubric`, `work_review_rubric`, `work_question_rubric` and `work_routing_weights` are cleared, so the shipped rubrics apply.

It runs once: the store remembers it ran, so a structured rubric you set afterwards (through `POST /v1/settings` or `POST /v1/work/routing`) is kept. A failure partway undoes what it did, keeps the settings, logs the error, and the next start tries again without duplicating files. Requests already running keep the rubrics they recorded.

## Rubrics are settings

Three rubrics are settings, so they change without a new build. `null` means the shipped rubric, which reproduces what was built in exactly (a test grades random answers under both). They are not edited in the Mac app (Settings, Rubrics holds [your rubric files](#your-rubric-files)), and the [migration](#your-rubric-files) to rubric files cleared them once; set them through the API.

### Grading rubric: `work_grading_rubric`

```json
{
  "categories": [
    {"id": "security", "label": "Security", "description": "exposure to attack, leaks or lost limits", "weight": 0.15,
     "facts": [{"id": "handles_untrusted_input", "question": "Parses or acts on input from users, files, the network or agents", "level": 3}]}
  ],
  "floors": [{"category": "security", "at_least": 5, "grade": 4}, {"category": "security", "at_least": 4, "grade": 3}],
  "risk": {"high": [{"category": "security", "at_least": 4}], "medium": [{"category": "security", "at_least": 3}]},
  "context": {"large": {"rules": [{"category": "blast_radius", "at_least": 4}], "scope_entries_over": 8},
              "medium": {"rules": [{"category": "blast_radius", "at_least": 3}], "scope_entries_over": 3}},
  "code_facts": {"several_files": "several_files", "touches_shared_code": "touches_shared_code", "spans_layers": "spans_layers", "cross_cutting": "cross_cutting",
                 "shared_code_dependents": 3, "layer_areas": 3, "cross_cutting_areas": 5}
}
```

- `categories[]`: `id` (lowercase letters, digits, underscores), `label`, `description` (shown to the master), `weight` (0 or more, not all zero) and `facts[]` of `{id, question, level 2-5}`. Fact ids are unique across the rubric.
- `floors[]`: `{category, at_least 1-5, grade 2-5}`; the largest grade of the floors that apply is the minimum grade.
- `risk.high` and `risk.medium`: lists of `{category, at_least}`; any one met is enough.
- `context.large` and `context.medium`: `{rules: [{category, at_least}], scope_entries_over}`; any rule met, or more scope entries than `scope_entries_over` (0 turns the scope test off), is enough.
- `code_facts`: the fact id each code-set fact sets (`""` turns it off) and the thresholds, each 1 to 100.

`work_routing_weights` (the older setting) is folded in: when no grading rubric is stored, its weights are the shipped rubric's category weights, so a config written before the rubric was a setting loses nothing. A stored grading rubric carries its own weights and wins. `POST /v1/work/routing {weights}` edits the weights of the stored rubric, or sets `work_routing_weights` when there is none. A value written for the old five categories (it has `breadth` or `risk_score`) reads as the shipped weights.

### Review rubric: `work_review_rubric`

A list of `{id, question, required?, when?}` (see [Review](#review)). Items can be added, removed and edited freely; `when` is `<category> >= N` and the category must be one of the grading rubric. While the setting is `null`, the shipped items whose `when` names a category the grading rubric lacks are left out. The whole-change review uses the items with the ids `acceptance_met`, `tests_pass`, `no_unrelated_changes`, `contracts` and `repo_rules` (conditions removed), or all items when none has those ids.

### Question rubric: `work_question_rubric`

The yes or no facts `answer_worker` requires, and the rule of the [gate](work.md#gated-answers):

```json
{
  "facts": [
    {"id": "changes_acceptance_or_scope", "question": "The answer changes the acceptance criteria or the scope of the work.", "forces_class": "scope", "important": true},
    {"id": "irreversible_or_external", "question": "...", "forces_class": "risky", "important": true},
    {"id": "security_relevant", "question": "...", "forces_class": "risky", "important": true},
    {"id": "adds_cost", "question": "...", "important": true},
    {"id": "owner_preference_only", "question": "...", "important": true}
  ],
  "none_rule": {"default_class": "approach", "by_fact": [{"fact": "owner_preference_only", "class": "assumption"}]}
}
```

- A true fact with `forces_class` makes the question that [decision class](work.md#autonomy) whatever the master stated; when several force a class the strongest wins (`risky` over `scope` over the rest, in the order approach, assumption, handoff, plan_revision, scope, risky).
- A true fact with `important` makes the decision important.
- `none_rule`: a question stated as class `none` (a pure lookup) with any true fact is still a decision: the class of the first `by_fact` entry whose fact is true, else `default_class`.

The `answer_worker` tool schema, its description, the master prompt and the consult message are generated from it.

### One rubric per request

A work item records the rubrics (grading, review, question and sensitive paths) in force **when it is created**: the JSON and a hash, on the work row (`rubrics_json`, `rubrics_hash`). Its master prompt, its `submit_plan_graph` and `answer_worker` schemas (served per session by the work MCP server through `POST /v1/work/tools`), the validation and grading of its graphs, the gate and its reviewers use that record, so editing Settings never changes a request that is already running. A request created before rubrics were recorded uses the shipped rubrics. A request across several projects also records each extra project's rubrics, from that project's shared settings, in `extra_repos`; the grading rubric and the gate are the main project's, and each piece's sensitive paths are its own project's. A graph records `rubric_version` and `rubric_hash`, the hash of the rubrics it was graded with. `GET /v1/work/{id}` answers `rubrics: {hash, current_hash, differs, shipped}`: `differs` is true when the settings have changed since the request was created.

### Validation

Saving any of them validates the whole result and a `400` lists every problem at once: ids that are not lowercase letters, digits and underscores or are not unique, levels outside 2 to 5, negative weights or all weights zero, no category or no fact, a floor, risk, context, `code_facts`, sensitive-path, review `when` or `forces_class` that names something that does not exist, and over-long or empty text.

## Tier derivation

A piece's **tier** (1 to 5) shows how demanding it is. It is passed to your routing scripts, shown with the piece and used for its cost estimate, but it does not choose a builder:

- start at the final grade;
- +1 when the kind is `investigation` or `infra`;
- -1 when the kind is `docs` (never below 1);
- +1 when the derived risk is `high`;
- +1 when the derived context is `large`;
- clamp to 1 to 5.

Raising the grade never lowers the tier. The steps taken are recorded with the assignment (`tier_steps`).

## Choosing the builder

Your [routing rubrics](#your-rubric-files) choose the builder, and nothing else does: there is no routing table and no cheapest-wins rule. A piece's builder is, in this order:

1. what a **routing script** chose for it (`{"builder": "opus", "effort": "high"}`; the first script by file name that names a builder wins, and the effort comes with it, empty meaning the tool's own default), else
2. the `model` the master put on the piece (which follows your markdown routing rubrics; it has no effort), else
3. nobody: the piece is **blocked** with "no routing rubric chose a builder for this piece, so you decide".

The choice is **final**. Routing (`factory.RouteChosen`, a pure function, property tested) only checks that it can run: its tool is installed, it is not rate limited right now (a plan limit window of its tool at 100%, from the limits the agents report), it has a price, and its **low** estimate fits what the request may still spend under its [cost cap](work.md#cost-cap) (no cap means no limit). When it cannot, the piece is blocked with the reason ("the routing script pick chose opus/high but it cannot take the piece (claude is rate limited right now), so you decide") and the owner is asked what to do (an `owner_question` with `data.kind` `piece_blocked`): choose a builder yourself ([Overrides](#overrides)) or retry later. No other model is tried. The piece is routed when the graph is stored and again, with the live budget, when it starts; the assignment records `preferred` and, for a script, `preferred_script`.

Models are the names the Claude CLI accepts for the planner (`haiku`, `sonnet`, `opus`, `fable`). An alias is priced as the newest model of its family in the [pricing catalog](models-and-budget.md); which agent runs a model is found the way sessions find it (the CLIs' own model lists). Scripts are told the models that can run now.

Guild ships a routing script (`balanced routing`) that picks haiku for documentation, opus for hard or risky work (and fable for the hardest, with a note to confirm), sonnet for the rest, a thinking effort for each, and the next stronger model that can run when its first choice cannot; switch it off in Settings, Rubrics to write your own or to try combinations.

### Estimates

The cost range of a piece comes from the [forecast](#forecasts) builder model, the same model the commission total uses: the piece's likely cost (P50) and its range from P15 to P85, priced on the piece's own traits (every rubric category score, every fact answered yes, its kind, its grade and its specificity, depending on the formula the cloud served) at the effort and model routing checks. That per-piece range counts the builder only and is what the budget check (its **low** end) and each piece's row use, both when the graph is routed and when the piece starts. An owner override and the routing simulation are priced the same way.

When the forecast has no price for the model (the pricing catalog does not know it), the range falls back to the **token table**: a token estimate times the model's price, the **low** 0.6 times and the **high** 2.0 times the estimate.

The token estimate is a table by grade (built in, not a setting): fresh input, output, cache-read tokens and the number of model requests, for a typical piece of that grade. It is scaled by kind (`kind_scale`, for example docs 0.5 and refactor 1.2), the output by effort (`effort_scale`: low 0.7, medium 1, high 1.4, xhigh 1.8, max 2.4) and the input and cache reads by context (`context_scale`: small 0.6, medium 1, large 2.5). The price uses the catalog rates at list price, including the **long-context** rate: it applies when one request's prompt (the usage divided by the number of requests) is above the model's threshold, not the whole run's.

### Forecasts

The cost you approve, and the time next to it, come from a **forecast** learnt in the Guild cloud from the finished pieces and commissions of every signed-in account (`cloudapi/forecast`). Each signed-in Mac sends the cloud a record of every finished piece and every commission: its grade breakdown, its models, what it cost and how long it took (see [Cloud sync](cloud-sync.md)). The cloud fits one forecast model on all of them, and every Mac computes its forecasts with the model the cloud last served it. It is deterministic: code computes it from the plan, the models and the fitted model, with no AI model involved after planning, so the same plan and fitted model always give the same numbers.

**What it counts.** Everything building the plan costs: each piece's builder, each piece's reviewer and the master's work after planning (answering consults, accepting pieces, the pull request). A piece's own range counts its builder only, which is about half of what a commission spends.

**How a piece is priced.** Each amount is modelled on a log scale, fitted by least squares on the recorded pieces:

- **Builder dollars** from the number of rubric facts the planner answered yes, the piece's final grade, its blast radius score and the log of the builder model's price against Sonnet. The yes count is the best predictor in the history: it predicts both the cost and the size of the change (lines in the merged diff) better than the grade or the token table.
- **Reviewer dollars** from the same piece features, times the reviewer model's price against Sonnet.
- **Master dollars** after planning from the log of the number of pieces, times the master model's price against Sonnet.
- **Piece minutes**, from the builder starting to the merge, from the same piece features.

**How the range is set.** The history's spread around the fit sets the range, from 15% below to 15% above (P15 to P85). Each piece's spread is scaled by its **specificity**, from 0 (vague) to 1 (exact): the mean of the share of its scope that names exact files (not folders or globs), the share of its acceptance criteria that name something checkable (a path, a command, a test, code in backticks) and how settled the rubric's ambiguity category scores it. A fully specific piece gets 0.6 times the typical spread, a half-specific one 1 times and a vague one 1.4 times. The pieces miss partly independently (20% of a miss is shared by the whole plan), so a plan of many pieces has a relatively narrower range than one piece.

**Feature sets.** The piece features above are the `base` set. The cloud also tries richer sets: `kind_effort` adds whether the piece is backend, UI or documentation work and the log of the builder's effort (low 0.7, medium 1, high 1.4, xhigh 1.8, max 2.4; no effort counts as medium), `categories` adds to that the rubric's ambiguity, security, external impact, novelty and verifiability scores (a missing category counts as 1), and the **rubric formula** (below) prices the piece from every criterion it was graded on. For each of builder dollars, reviewer dollars and piece minutes it **backtests** every set: it leaves one commission out at a time, fits the rest and forecasts the pieces it left out. The sets are tried from fewest features up, starting from `base` and ending with the rubric formula: a richer set replaces the one chosen so far only when its typical miss is at least 2% smaller than that set's, so between sets that do about as well the one with fewer features wins. The master and planning parts always use the log of the number of pieces.

**Formulas.** A piece model can also carry its own list of **terms**, the feature set `terms`: its features are a constant and the value of each term, in order (and, for builder dollars, the log price ratio after them). Because the terms travel inside the served model, a formula tuned in the cloud reaches every Mac without a new Guild release. The terms are:

| Term | Value |
| --- | --- |
| `category:<id>` | the score of that rubric category, 1 to 5 (1 when the piece has none) |
| `fact:<id>` | 1 when the grade found that rubric fact true of the piece, else 0 |
| `kind:<kind>` | 1 when the piece is of that kind, else 0 |
| `yes`, `grade`, `blast`, `specificity`, `log_effort` | the yes count, final grade, blast radius score, specificity and log of the effort's scale, as in the sets above |

An id is 1 to 64 of `a-z`, `0-9` and `_`. A formula has at most 128 terms, none twice, and a ridge strength **lambda** from 0 to 1000: the fit adds lambda to every coefficient but the constant, pulling them towards 0 so that a formula of many terms does not fit the noise of a small history (a lambda under 0.001 fits with 0.001, as the named sets do). The named sets are formulas too: `base` is `yes`, `grade`, `blast`.

**The rubric formula** is built from the records: `category:<id>` for every category any piece was scored on, `fact:<id>` for every fact true of at least 5 pieces, and `kind:backend`, `kind:ui`, `kind:docs` and `log_effort`, sorted. It leaves out the grade, the yes count and the blast radius on purpose: the estimate comes from the criteria themselves, not from the grade they add up to. The cloud backtests it at lambda 0.3, 1, 3 and 10, keeps the lambda that misses least, and offers it as the richest set (its score is named `rubric`). When there would be more than 128 terms, the criteria of the fewest pieces are left out.

**Pinned formulas.** In the cloud's admin dashboard the owner can backtest any formula on the stored records and **pin** one to builder dollars, reviewer dollars or piece minutes. A pinned part is fitted on its formula (its score is named `pinned`) instead of being chosen automatically; clearing the pin brings back the automatic choice. A Mac older than the `terms` feature set refuses a model that uses it, logs a warning and keeps the model it had.

**Where the model comes from.** With at least 20 recorded merged pieces (10 finished commissions for the master and planning parts) the cloud fits the forecast on its newest records, and the model's `basis` is `history`. A part with too few records keeps the shipped first cut, which was fitted on every commission available when it was made, and says `defaults`. A Mac uses the last model the cloud served it (kept across restarts); a Mac that is not signed in, or has not been served one yet, uses the shipped first cut, and the Mac app adds "(rough guess)" to the time. Nothing is fitted on the Mac.

**How good the first cut was.** Leaving each commission out of the fit and forecasting it from the others (27 finished commissions): the actual cost of building fell inside the range for 20 of 27, against 7 of 27 for the old estimate; the typical miss of the likely cost was 1.34 times, against 2.81 times; the typical range was 2.5 times wide (high over low), against 3.3 times. The time was within its P85 for 21 of 27, with a typical miss of 1.45 times.

The forecast is `est_low_micros`, `est_high_micros`, `est_low_usd`, `est_high_usd`, `est_usd` (the likely cost) and `forecast` (`{p50_micros, low_micros, high_micros, builders_micros, reviewers_micros, master_micros, specificity, basis}`) in `GET /v1/work/{id}/graph`, and `estimate_low_usd`, `estimate_high_usd`, `estimate_usd` and the `_micros` pair in the `plan_graded` entry, the handoff `approval_request` and the reply of `submit_plan_graph`. When a model of the plan has no price there is no forecast, and the range is the sum of the pieces' routing estimates (builders only).

### Planning estimate

When a commission starts, the cheapest Claude model (Haiku) reads its title and objective and guesses how many build pieces its plan will have. That guess is the only thing a model contributes. Code turns it into the planning phase's likely cost and range on the master's model, and its likely and P85 time until the plan is ready for approval, from a fit of past planning on the guessed number of pieces. If the guess fails the forecast assumes two pieces, the most common plan size. The forecast is written once, as a `planning_estimate` ledger entry, so it does not change afterwards, and it is `planning_estimate` in `GET /v1/work/{id}` (`{guess_pieces, sized_by, p50_micros, low_micros, high_micros, usd, low_usd, high_usd, p50_sec, p85_sec, basis}`). While the commission is planning the Mac app's Spend card shows it: "Planning is likely to cost $1.60 ($1.10 to $2.40) and take about 5 min, up to 12 min."

The guess is what makes this useful: the number of pieces predicts planning cost and time much better than the length of the request. Leaving each of 30 commissions out, the planning cost fell inside its range for 21 of 30 (typical miss 1.67 times) and the planning time within its P85 for 25 of 30. The cloud fits planning on the recorded commissions once 10 of them have a guess; before that, and on a Mac without a model from the cloud, it uses the first cut.

### Time estimate

Next to the cost range you see how long the plan is likely to take: "Likely done in about 1 h, up to 3 h after you approve". It runs from the moment you approve and covers building and reviewing the pieces. The time you take to approve is not in it. The time a builder spends waiting for an answer during a piece is: it is part of how long past pieces took, so it is part of the estimate.

Code works it out (`factory.EstimateDuration`, no model involved):

1. **How long one piece takes.** The forecast's piece minutes (see [Forecasts](#forecasts)): the likely time (**P50**) and the time most pieces stay under (**P85**), which is closer to the P50 for a specific piece than for a vague one.
2. **How long the plan takes.** The pieces are scheduled the way [execution](#execution-parallel-builders) runs them: a piece starts after the pieces it depends on, at most `work_max_builders` at once, the highest grade first. The plan's P50 is the finish of that schedule with every piece at its P50, and its P85 the same with every piece at its P85. Pieces that are already merged or skipped take no time and the pieces that waited for them can start at once; a piece that is being built counts in full, so once building has started the estimate is the time left, and errs on the long side (the Mac app then says "about 1 h more" instead of "after you approve").

The estimate is recomputed whenever the graph is viewed and is not stored. Once every piece is finished or failed there is nothing left to estimate and it is left out. It is `estimate_p50_sec`, `estimate_p85_sec` (seconds) and `estimate_time_basis` (`history` when the model was fitted on recorded pieces, `defaults` for the shipped first cut) in `GET /v1/work/{id}/graph`, in the `plan_graded` entry, in the handoff `approval_request` and in the reply of `submit_plan_graph`.

### Worked example

A backend piece with sub-scores that grade it 3, risk `high`, context `medium`:

1. Tier: grade 3, +1 high risk = **tier 4**.
2. Your routing script `pick` prints `{"api": {"builder": "sonnet", "effort": "high"}}` for it.
3. Sonnet is installed, not rate limited and priced, and its estimate (about $0.40 to $1.32 for a grade 3 backend piece at high effort, at list price) fits the budget.
4. The piece is assigned **sonnet/high**, and the reason reads "tier 4 (grade 3, +1 high risk): the routing script pick chose sonnet/high, estimated $0.40 to $1.32".
5. If sonnet were rate limited the piece would be blocked and you would be asked, not moved to opus.

## When a builder cannot finish

A piece that fails verification, is sent back `review_rounds` times or exceeds its consult limit is **not** moved to a stronger builder by code: routing rubrics choose a builder once, when the plan is graded. The piece fails with the reason recorded and the owner is asked (an `owner_question` with `data.kind` `piece_failed`): choose another builder for it ([Overrides](#overrides)), retry it with the same builder or skip it. The branch keeps what was done.

## Overrides

You can choose the model and effort of a piece yourself: `POST /v1/work/{id}/pieces/{piece}/route {model, effort}` (or `guild work route WORK PIECE MODEL [EFFORT]`). The choice is recorded as an `overridden` assignment (a `routing` entry from `owner`) with its estimate, and routing respects it whenever the graph is routed again, even when the master submits a revised graph. An override is not checked for availability.

## Execution: parallel builders

A work item **with a plan graph** is built by one **builder** session per piece, in parallel where the graph allows, and ends in **one pull request**. A work item **without** a graph keeps the single worker of [structured work](work.md#the-worker) (and `work_worker_model`); so does one whose single worker was already started before the graph existed.

### Piece lifecycle

| Status | Means | Next |
|---|---|---|
| `planned` | Waiting for its dependencies. | `ready` when every dependency is `merged` (or `skipped`). |
| `ready` | Startable. | `building` when the scheduler picks it (or `blocked` if routing finds no builder now). |
| `building` | A builder session works on it, in its own worktree and branch. | `reviewing` on `report_done`. |
| `reviewing` | An independent [reviewer](#review) checks it. The Mac app says "Being reviewed". | `verifying` when the review is submitted. |
| `verifying` | The master reads the review and decides; after `accept_piece` its merge is pending. | `merged`; back to `building` when sent back or on a merge conflict. |
| `merged` | In the integration branch (`merged_sha`). | Terminal. |
| `blocked` | Routing found nobody to build it, or its merge conflicted twice. A decision waits for you. | `planned` after `retry` or an override. |
| `failed` | Sent back or consulted too often, its builder kept ending, or it failed in another way. A decision waits for you. | `planned` after `retry` or after you choose a builder. |
| `skipped` | You dropped it. It counts as done for its dependents. | Terminal. |

The work item's phases stay as they were: `implementing` while any piece is being built, `verifying` once every piece is merged (the master verifies the integrated branch), `done` after `complete_work`. A piece row also keeps `session`, `branch`, `worktree`, `attempts`, `escalations`, `rejections`, `review_round`, `reviewer_session`, `merge_attempts`, `merged_sha`, `started_at`, `finished_at` and `fail_reason`; its cost is derived from the usage of the sessions it has had.

### The integration branch

When the plan is handed off (approved, or auto-approved by the policy) the daemon creates `agent/<slug>-<hex>` from the work's start point in its **own worktree**. Only the daemon writes there, never an agent. Each builder's branch is cut from the integration branch's tip **at the moment its piece starts**, so it already sees everything merged before. The master reads the integration worktree and every builder's worktree read-only.

### The scheduler

`factory.Next(graph, pieces, limits)` is a pure function that returns the pieces to start now: status `ready`, every dependency done, within `work_max_builders` (default 3, 1 to 8; building and verifying pieces both hold a builder) and within the budget (the remaining cost cap minus the low estimates of the running pieces). The order is grade, highest first, then id. A piece that does not fit the budget is passed over for a cheaper one; if nothing runs and nothing fits the first goes through, so that routing blocks it with a decision instead of the work stalling in silence.

The route of each piece is decided **when it starts** (`factory.RouteChosen`, or the owner's override) with the budget as it is then, and written to the ledger as a `routing` entry with `data.live` true. A piece whose chosen builder cannot take it, or that nobody chose a builder for, becomes `blocked` with an `owner_question` of kind `piece_blocked`.

### Merging

When the master calls `accept_piece(piece, note)` the daemon, in the integration worktree and one merge at a time per work item, runs `git merge --no-ff` of the piece's branch (what the builder left uncommitted is committed to its branch first) and records `merged_sha`; the pieces that depended on it become `ready`. A branch already contained in the integration branch (a crash after the merge commit) is recognised and recorded without a second merge. A merge that fails is aborted and the worktree is verified clean; a dirty or half-merged integration worktree is reset first and a `progress` entry says what was discarded. History is never rewritten and nothing is force-pushed.

A **conflict** writes a `merge_conflict` entry listing the files and tells the piece's builder to merge the integration branch into its own and resolve; when it reports done again the daemon retries without asking the master. The second conflict makes the piece `blocked` and raises an `owner_question` of kind `merge_conflict`.

### When a builder cannot finish

A piece fails (`failed`, with a `piece_failed` entry and an `owner_question` of kind `piece_failed`) when the master has sent it back `review_rounds` times (3 unless the commission carries its own, set when it is created), when its builder sends more than `consult_limit` consults (4 unless the commission carries its own), or when its builder's session keeps exiting. Code does not move it to another builder: your routing rubrics chose one when the plan was graded, and there is no table to climb. The old session is closed by the normal path, what it left uncommitted is committed to the piece's branch, and you decide: choose a builder for it ([Overrides](#overrides); it starts again on the same branch with a bootstrap of the piece, the plan, what the branch holds and what the master said so far), retry it or skip it.

### One pull request

When every piece is merged the master verifies the **integrated** branch (`refresh_workspace` with no arguments checks out the integration tip into its scratch folder), then calls `complete_work(report)`. The daemon then pushes the integration branch and opens **one draft pull request** (one in each project with merged pieces, for a commission across [several projects](work.md#several-projects)) (title from the work, body from the plan: objective, the pieces with their builders and costs, the acceptance checklist and the report), records a `deliverable` ledger entry (`data.pr_url`, `data.url`, `data.number`), and the work waits with the pull request open (phases `pr_open` to `in_review`) rather than closing. Later changes to the pull request are [tweak rounds](work.md#tweak-rounds), which push to the same pull request. If the push or the pull request fails, an `owner_question` of kind `pr_failed` is raised, the branch and the work stay, and `POST /v1/work/{id}/pr/retry` tries again. `WorkDetail.deliverables` lists it.

### Recovery

Everything is derived from the database and git, and reconcile is idempotent. After a restart builders are resumed (or relaunched fresh from their bootstrap), a piece is claimed with one conditional update so it never starts twice, a merge commit that is already there is recorded rather than repeated, and a dirty integration worktree is reset after being logged. Pausing stops scheduling and merging and interrupts every builder; cancelling closes them, removes the builder and integration worktrees and deletes only branches that hold no commits.

## Review

Every piece of a work item built by pieces is reviewed by an independent agent before the master may accept it. A work item with the single worker has no review.

**Reviewer.** A Claude chat session (role `reviewer`) that may not change the code, in a scratch checkout of the builder's branch. There is one per piece, reused across rounds so it can check its own earlier findings; it is closed when the piece is merged, failed or skipped. It runs on `work_reviewer_effort` (default `medium`) and on a model chosen for the piece: your routing script's `reviewer`, else the master's `reviewer_model`, else `work_reviewer_model` (default `sonnet`). A chosen model is used only when its tool is installed and it has a price; otherwise the setting is used and the reason says why ("opus was not available, so the built-in reviewer was used"). When what is installed and priced cannot be read, a chosen model cannot be checked and the setting is used too ("the chosen reviewer model could not be checked, so the built-in reviewer was used"). A reviewer that was started but not recorded before the daemon stopped is recorded with the model its session runs on; if that is no longer what would be chosen, the reason is "recorded after a restart". The reviewer of the whole change always uses the setting. The `review_started` entry records the model, who chose it (`model_by`: `script`, `master`, `setting` or `fallback`) and why (`model_reason`); the graph shows it as the piece's `reviewer` `{model, by, reason}`, and the Mac app's piece detail says it in plain words. Its cost counts in the piece's cost and under the cost cap. The reviewer can ask the master questions with `consult_manager`, which are recorded like the builders' ([questions](work.md#questions)).

**What it checks.** The review rubric is a list of items `{id, question, required, when?}`; `when` limits an item to pieces whose category scores high enough (for example `security >= 3`). The shipped items: acceptance criteria met, only the piece's scope changed, new behaviour has tests, tests and build pass, no unrelated changes, errors are handled, security (required when security is 3 or more), public contracts change only as planned (required when outside effects is 3 or more) and the repository's own rules are followed. Settings can replace the list (`work_review_rubric`, see [Rubrics are settings](#rubrics-are-settings)); a request keeps the list it was created with. The reviewer also checks the piece's own `review` requirements from the graph.

**`submit_review`.** The reviewer gives a result (`pass`, `fail`, `unverified` or `na`, with evidence) for **every** item and requirement, and findings `{severity: blocker|major|minor, file, line, requirement, what, fix}`. The **verdict is computed by code**, never chosen: `changes_requested` when a required item or requirement fails, or any finding is a blocker or major; otherwise `approved`.

**What a reviewer may run.** A reviewer cannot edit files, and git and `gh` stay read-only for it: no commit, merge, push, branch switch or change on GitHub. Everything else that checks the work may run: tests, builds, linters, scripts, `go run`, environment variables (`export DEVELOPER_DIR=...`) and preview environments, so it can start a dev server or a preview build and check a feature end to end. Its shell still runs in the OS sandbox: it writes only to its scratch checkout, temporary folders and build caches, it may listen on and call `localhost`, it reaches only the hosts in `readonly_allowed_hosts` (by default the Go module proxy and GitHub, see [Settings](settings.md)), and it cannot reach the daemon's socket. A shell command the guard allows gets an explicit allow, so Claude Code's no-prompts mode does not refuse a compound command (`export … &&`, `for`, `$(…)`) the guard has checked. The guard (`guild hook guard-verify`) also refuses `guild`, `sudo`, `open`, `osascript`, `launchctl` and `ssh`, and a command substitution that hides `git`, `gh` or `guild`. A change to a tracked file is reset by the tripwire and reported to you. SwiftPM's own sandbox cannot start inside this one, so the reviewer runs `swift build` and `swift test` with `--disable-sandbox`.

**Could not check.** When the guard or the sandbox refuses a command (for example a check that needs another machine), the reviewer marks the item `unverified` (allowed for any item, required ones too), with evidence naming the command and the refusal, never `pass`. `unverified` does not by itself ask for changes, because the builder cannot fix the reviewer's sandbox. The review carries `unverified` (the item ids) and `unverified_required`, and the message to the master lists them under "The reviewer could not check". Accepting over a review with unverified **required** items needs a `note` saying how the master covered them (it may say it relies on the builder's reported output); it is recorded on the `piece_accepted` entry as `data.unverified` and `data.unverified_note`. The whole-change review works the same: `complete_work` then needs `unverified_note`, recorded on the completion entry. Plans should name acceptance checks the reviewer can run on this Mac without changing the code.

**Lifecycle.** The builder's `report_done` moves the piece to `reviewing` and `review_round` goes up by one (a `report_done` after a merge conflict skips the review). The `review` entry goes to the master and the piece moves to `verifying`. The master decides:

- `instruct_worker(piece, message)` sends the **same builder session** back with the findings it agrees with; the builder's next `report_done` starts the next round in the same reviewer session;
- `accept_piece(piece, note)` merges it. It is refused while the current round has no review. Accepting over a `changes_requested` verdict needs `waive: "<reason>"`; the reason is recorded on the `piece_accepted` entry (`waived`, `waive_reason`) and shown to you. The master has the last word, but you can see it.

**Too many rounds.** After `review_rounds` send-backs (3 unless the commission says otherwise) the piece fails for you to decide, as described under [When a builder cannot finish](#when-a-builder-cannot-finish).

**Whole-change review.** When a plan has two or more pieces and all are merged, the same machinery runs once on the integration branch with the whole-change items. `complete_work` is refused until it arrives; if it asked for changes, completing needs `waive`, recorded on the completion entry. Its findings are not sent back to builders whose pieces are merged: the master waives them with a reason, or raises a decision for you.

## Request type

`complete_work` requires `type`, one of `feature` (New feature), `fix`, `improvement`, `maintenance` or `investigation`, and takes an optional one-line `type_reason`. The master prompt tells it to choose from what was actually delivered (the integrated diff and the merged pieces), not from how the request was first worded. A call without a valid `type` is refused. The work row stores `type`, `type_source` (`planner`) and `type_reason`, and `WorkDetail.work` and the work list carry `type`, `type_label` (empty type reads "Not tagged yet"), `type_source` and `type_reason`. The [business report](analytics.md#business-report) groups spend and lead time by type; for work that ended without a tag it guesses one from the piece kinds (`docs`, `refactor`, `infra` and `test` mostly: maintenance; `investigation`: investigation; otherwise feature) and marks it `guessed`, without storing it.

## Configuration

| Setting | Meaning |
|---|---|
| `work_grading_rubric` | JSON grading rubric: categories with facts and weights, floors, risk and context rules, code facts (see [Rubrics are settings](#rubrics-are-settings)); `null` uses the shipped rubric. |
| `work_question_rubric` | JSON `{facts: [{id, question, forces_class?, important}], none_rule: {default_class, by_fact}}`: what `answer_worker` requires and how the gate decides; `null` uses the shipped one. |
| `work_routing_weights` | JSON with one weight per category id (the shipped ones: `{ambiguity, blast_radius, security, external_impact, cost, latency, novelty, verifiability}`); `null` uses the defaults. Used only while there is no `work_grading_rubric`, which carries its own weights. A stored value with the old five keys reads as the defaults. |
| `work_sensitive_paths` | JSON `{glob: fact_id}`: a scope entry reaching a glob sets that fact (a fact of the grading rubric). `null` uses the shipped paths that fit the rubric. |
| `work_review_rubric` | JSON list of review items `{id, question, required?, when?}`; `when` names a category of the grading rubric; `null` uses the shipped items. |
| `work_planner_model`, `work_planner_effort` | The master a new request starts with. When empty, the older `work_manager_model` and `work_manager_effort` apply, so settings written before v2 keep working. The master is always a Claude chat model. |

The routing table, the cost numbers and the reviewer's model, effort and rounds are no longer settings: your [routing rubrics](#your-rubric-files) choose the builder, its effort and the reviewer (else sonnet at medium effort), and a piece gets 3 send-backs unless the commission says otherwise. Older settings files that still hold `work_routing`, `work_token_estimates`, `work_reviewer_model`, `work_reviewer_effort` or `work_review_rounds` load as before and the values are ignored (setting one is refused as an unknown setting).

See [Settings](settings.md). The grading settings are validated when saved: a bad weight, an unknown fact in the sensitive paths and every invalid rubric are all refused, with every problem listed. Requests created earlier keep the rubrics they were created with.

## The master

`POST /v1/work` takes `planner_model` and `planner_effort` (the older `manager_model` and `manager_effort` still work; the master fields win). Both default from the settings above. A model that is not a Claude model is a `400`: the master must be a Claude chat model, because its read-only limits are enforced by Claude Code. `WorkDetail` shows `planner_model` and `planner_effort`.

## API

All routes are in [`api/openapi.json`](https://github.com/nickreck/Guild/blob/master/api/openapi.json).

| Route | Does |
|---|---|
| `GET /v1/work/routing` | `{weights, defaults, rubric, rubric_version, sensitive_paths, review_rubric, review_rubric_default, grading_rubric, grading_rubric_default, question_rubric, question_rubric_default, decision_classes, customized, planner, models, kinds, risks, contexts, efforts}`: what is in force (the three rubrics and sensitive paths), the shipped defaults, which parts are customized (`customized.grading_rubric`, `review_rubric`, `question_rubric` and the older parts) and the models a routing script can pick with price and availability. `weights` and `rubric` are views of `grading_rubric` (category weights by id; its categories). `decision_classes` are the classes a question fact may force, weakest first. |
| `POST /v1/work/routing` | `{weights?, sensitive_paths?, grading_rubric?, review_rubric?, question_rubric?, reset?}`: save (each present part replaces that part) and answer the same reply. `reset` lists parts to return to the defaults (`weights`, `sensitive_paths`, `grading_rubric`, `review_rubric`, `question_rubric` or `all`). The whole result is validated together: `400` lists every problem, and nothing is saved. Only requests created afterwards use the new rubrics. |
| `POST /v1/work/tools` | `{session, token}`: the tool list of a work session with the `submit_plan_graph` and `answer_worker` schemas generated from the rubrics recorded on its work item. Called by `guild work-mcp`; not for the app. |
| `POST /v1/work/routing/simulate` | `{kind?, grade? or facts?, scope?, risk?, context?, budget_usd?}`: route a hypothetical piece (kind defaults to `backend`, risk to `low`, context to `medium`). `facts` is `{fact_id: true}` for the facts that are yes (the rest are no); the piece is graded from them and its risk and context are derived, and `scope` (files it touches) sets the facts of the sensitive paths it reaches and is given to the scripts. The routing scripts that are on run on it as they do for a plan, and their choice is routed. Answers `{request, grade?, tier, tier_steps, status, model, effort, tool, reason, script?, candidates: [{model, effort, tool, eligible, rejected?, est_low_micros, est_high_micros, chosen?}] (the chosen builder and why it was refused, if it was), est_low_usd, est_high_usd, assignment, reviewer: {model, effort, by, script?, reason}, scripts_ran, script_problems: [{script, reason}]}`. |
| `GET /v1/work/{id}/graph` | `{graph}`: the newest plan graph with grades and routing, or `{graph: null}`. |
| `GET /v1/work/{id}/pieces/{piece}/reviews` | `{piece, reviews}`: every review of the piece, oldest first: `{entry, round, verdict, items: [{id, result, evidence}], findings, summary, reviewer_session, model, unverified?, unverified_required?, at}`. `404` for an unknown piece. |
| `GET /v1/work/{id}/questions`, `GET /v1/work/questions` | The questions builders and reviewers asked the master; see [Structured work](work.md#questions). |
| `POST /v1/work/{id}/pieces/{piece}/route` | `{model, effort?}`: override the route of a piece. Answers a `WorkDetail`. `400` for an unknown model, effort or piece; `409` when there is no graph. |
| `GET /v1/work/{id}` | `WorkDetail` gains `graph`, `plan_grade`, `planner_model`, `planner_effort`, `piece_counts` (`{planned, ready, building, reviewing, verifying, merged, blocked, failed, skipped}`), `integration` (`{branch, tip, worktree}`; absent before building) and `deliverables` (`[{kind: "pr", url, number, title, state, repo?}]`: the integration pull request (one per project with merged pieces, where `repo` names an extra project), and the pull requests of builder or single-worker sessions). |
| `POST /v1/work/{id}/pieces/{piece}/retry` | Run a `failed` or `blocked` piece again from a fresh route on its own branch; withdraws its decisions. `409` otherwise. |
| `POST /v1/work/{id}/pieces/{piece}/skip` | `{confirm: true}`: drop the piece; its dependents go ahead without it. `409` without `confirm` (naming the dependents). |
| `POST /v1/work/{id}/pr/retry` | Try the push and the pull request again after a `pr_failed` decision. `409` unless the work is done, has an integration branch and no pull request. |
| `GET /v1/work` | Each summary gains `pieces_total`, `pieces_done`, `piece_counts`, `cost_micros`, `cost_usd`, `planner_model`, `planner_effort`, `plan_grade` and `deliverables`; `?limit=N` (default 200, 1 to 1000, newest first) alongside `?all=1`. |

`graph` is `{version, plan_version, rubric_version, rubric_hash?, stale?, plan_grade, plan_grade_reasons?, max_piece_grade, est_low_micros, est_high_micros, est_low_usd, est_high_usd, blocked, created_at, pieces}`. `version` is the plan version the graph belongs to; `stale` is true when the plan has been revised since. Each piece is `{id, title, kind, scope, acceptance, depends_on, risk, est_context, facts, review_requirements?, rationale?, grade, grade_detail (see [Grading](#grading)), tier, status, blocked_reason?, model?, effort?, est_low_micros, est_high_micros, est_low_usd, est_high_usd, overridden?, assignment?}` where `status` is one of the [lifecycle](#piece-lifecycle) statuses and `assignment` is the full routing result (`reason`, `tier_steps`, `considered`, `escalations?`). Each piece also has `session`, `branch`, `worktree`, `attempts`, `escalations`, `rejections`, `merge_attempts`, `review_round`, `reviewer_session?`, `review?` (the newest review: `{round, verdict, findings, summary}`), `cost_micros`, `cost_usd`, `merged_sha`, `fail_reason`, `started_at` and `finished_at`.

## Ledger entries

- **`routing`** (system to owner; from `owner` for an override): one per piece each time a graph is routed. `title` is "Piece api: sonnet/high (tier 4)", `body` the reason. `data`: `{piece, title, version, kind, inputs: {kind, grade, risk, context, computed_grade, mean}, grade, tier, tier_steps, status, model, effort, tool, overridden, est_low_micros, est_high_micros, est_low_usd, est_high_usd, reason, considered: [...], assignment}`; an override adds `previous: {model, effort, overridden}`.
- **`plan_graded`** (system to owner): `title` "Plan graded 4 of 5". `data`: `{version, plan_grade, max_piece_grade, reasons?, estimate_low_usd, estimate_high_usd, estimate_usd, estimate_low_micros, estimate_high_micros, estimate_p50_sec, estimate_p85_sec, estimate_time_basis, pieces, blocked_pieces, hash}`.
- The **`approval_request`** of kind `handoff` gains `data.estimate_low_usd`, `data.estimate_high_usd`, `data.estimate_usd` (the [forecast](#forecasts); and the `_micros` pair), `data.estimate_p50_sec`, `data.estimate_p85_sec`, `data.estimate_time_basis`, `data.plan_grade`, `data.pieces` and `data.blocked_pieces` when a graph exists for the plan version, whether it was submitted before or after `submit_plan`; an override refreshes them.
- **`planning_estimate`** (system): the [planning estimate](#planning-estimate), written once when the commission starts. `body` says it in words; `data` is as in `GET /v1/work/{id}`.
- An **`owner_question`** with `data.kind` `piece_blocked` (`data.piece`, `data.reason`) asks what to do about a piece no candidate can take. It is withdrawn when the piece routes.
- **`script_failed`** (system to owner): one of your [estimating or routing scripts](#estimating-and-routing-scripts) failed when a graph was submitted and was left out. `title` "Your routing script pick failed", `body` the reason and the end of its output. `data`: `{use, script, reason, output, version}`. The same failure on the same graph is recorded once.

- **Piece lifecycle entries**, each with `data.piece`: `piece_started` (`{session, worktree, branch, model, effort, tier, attempt}`; the sessions it lists are what the piece's cost is summed from), `review_started` (`{session, worktree, model, effort, model_by, model_reason}`; empty piece for the whole change), `piece_done` (the builder's `{summary, verification, after_conflict}`), `piece_accepted` (`{note, review_round, verdict, waived?, waive_reason?, unverified?, unverified_note?}`), `review_requested` and `review` (`{piece, round, verdict, items, findings, summary, reviewer_session, model, unverified?, unverified_required?}`; `integration: true` and no piece for the whole-change review), `piece_merged` (`{sha, session, branch, integration_branch, repo}`; `repo` is the piece's project, empty or missing for the main one), `piece_failed` (`{reason, escalations, branch}`), `piece_escalated` (older work only: `{reason, from_tier, to_tier, model, effort, old_session, escalations}`), `merge_conflict` (`{files, attempt, integration_branch, branch}`) and `deliverable` (`{kind: "pr", url, number, title, state, branch, repo?}`; `repo` names an extra project; it notifies you). A `routing` entry written when a piece starts has `data.live` and `data.attempt`.
- **`owner_question`** kinds for pieces: `piece_blocked`, `piece_failed`, `merge_conflict` (each with `data.piece`) and `pr_failed`.

Submitting the same graph again, with the same routing, writes nothing. A graph whose pieces are already being built is not replaced (`409`). Entries are keyed by a hash of the graph and its routing, so a restart cannot duplicate them.

## Command line

`guild work graph WORK`, `work questions [WORK]`, `work pieces WORK`, `work piece retry|skip WORK PIECE`, `work pr retry WORK`, `work route WORK PIECE MODEL [EFFORT]`, `work route show` and `work route simulate`; see [Command line](command-line.md).
