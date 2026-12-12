# Analytics

Analytics answers "where did my time go?" from three sources: activity agentctl recorded live, history it imports from before agentctl, and meetings you import. It also reports spend per agent.

```bash
agentctl analytics [--day|--week|--month] [-p|--previous N] [--from DATE --to DATE]
                   [--view time|activity|sessions|trends|all] [--repo NAME] [--idle MINUTES]
                   [--no-history] [--refresh] [--detail] [--csv|--json]
agentctl analytics import
agentctl timesheet            # same as analytics --view time
```

## Flags

| Flag | Meaning |
| --- | --- |
| `--day`, `--week`, `--month` | Window. Default is the current month. A week starts on Monday |
| `-p`, `--previous N` | Go N windows back (`--week -p 1` is last week) |
| `--from`, `--to` | Exact days, `YYYY-MM-DD`. `--to` is inclusive; `--from` alone is that one day. They override the window |
| `--view` | `time` (alias `hours`), `activity`, `sessions`, `trends` or `all` (default) |
| `--repo NAME` | Only this repo |
| `--idle MINUTES` | Idle threshold for this report. Default is the `timesheet_idle_min` setting |
| `--no-history` | Leave out imported history; use only the live log |
| `--refresh` | Import history before building the report |
| `--detail` | List every session, branch and pull request instead of the top 10 to 15 |
| `--csv` | Print only the Hours table as CSV |
| `--json` | Print the whole report as JSON |

`--csv` and `--json` cannot be combined. `timesheet` takes the same flags.

## What is measured

Time is counted per minute in three ways that overlap, because you can watch while the agent works. A minute is counted as the longest of the three.

- **Typing**: you sent input to a session.
- **Watching**: the session was on screen in the app.
- **Agents**: the session was in the `working` status.

Live recording needs `activity_log` on (the default). Pauses of up to `idle` minutes between active minutes in the same repo and day are counted as work in the Hours table, so a coffee refill does not split a stretch.

## Views

- **Hours** (`time`): a table with one row per repo and one column per day, as `H:MM:SS`. This is the CSV.
- **Activity**: totals for typing, watching, agents and meetings; per repo; per agent with tokens and spend (`unavailable` when unpriced, see [Models and budget](models-and-budget.md)); the top branches and pull requests; your prompt count and the agent's tool call count for the window; and how much work overlapped meetings.
- **Sessions**: each session with repo, tool, and its typing, watching and agent time, largest first.
- **Trends**: per day, then busy hours of the day and days of the week as bars.

In the Mac app (`t`) the same data is in tabs: Overview, Time, Repos, Branches, Pull requests, Agents, Sessions, Trends and Spend, for a day, week or month.

## History import

Before agentctl existed you still used the agents. The daemon reads that history at start and every 30 minutes, and `analytics import` or `--refresh` does it on demand. It is incremental and idempotent: a file is read only from where the last run stopped, and a minute is never counted twice.

| Source | Where | Counted as |
| --- | --- | --- |
| Claude Code | `~/.claude/projects/*/*.jsonl` | Your typed prompts, reading time and agent activity |
| Grok | `~/.grok/sessions/*/prompt_history.jsonl` | Your prompts and the reading time after them |
| Git | `git log --all` of each repo you added, for commits by the repo's `user.email` | One minute of typing per commit |

Rules:

- Only the time, folder, branch and session id of each line is read. Message text is never read or stored.
- Only repos in your saved list count (added with `repo add` or `repo clone`), including their linked worktrees and agentctl's own worktrees. Folders found through `repos_dir` alone are not imported until added.
- A prompt counts as one minute typing, the next 10 minutes as reading, and agent lines as agent minutes with gaps of up to 3 minutes bridged. Each counted minute is a flat 60 seconds because the sources have no finer clock.
- A minute the live log already saw in a repo is never replaced by history; the history still contributes its prompt and tool-call counts.
- A commit is dropped when an agent was active in the repo within 10 minutes, because the agent probably made it.
- A conversation that agentctl ran is attached to its agentctl session. Others appear as history-only sessions.
- `--no-history` leaves all of this out. When history contributed, the report says how much.

Cursor history and memory history are not imported.

## Meetings

Import meetings from a JSON file, a list of objects (or `{"meetings":[...]}`) with `title`, `start` and `end` as RFC 3339 times, and optionally `id`, `repo`, `kind` (`meeting`, the default, or `ooo`) and `category`:

```json
[{"title": "Planning", "start": "2026-12-14T10:00:00-05:00", "end": "2026-12-14T10:30:00-05:00", "repo": "api", "category": "Pricing (1006802)"},
 {"title": "Out of office", "kind": "ooo", "start": "2026-12-15T09:00:00-05:00", "end": "2026-12-15T17:00:00-05:00"}]
```

```bash
agentctl meetings import meetings.json
agentctl meetings ls [--json]
agentctl meetings clear
```

A meeting is counted once, as the meeting, for exactly the seconds it covers. Your typing or watching inside it is counted as overlap and removed from repo hours; agent time is not touched. A meeting with a `repo` is attributed to it; without one it appears under `(meetings)`. Importing the same `id` again updates it. A meeting without an `id` gets a stable one made from its start, end and title (title compared without case or surrounding spaces), so importing the same file again replaces those meetings instead of duplicating them. A repo change on re-import updates the existing meeting.

### Out of office

A block with `"kind": "ooo"` is its own category, `Out of office`. If you worked during it, that still counts as work, and only the unworked rest of the block is out of office. A meeting inside it counts as the meeting. The report gives `overview.out_of_office_sec` and `overview.worked_out_of_office_sec`, a per-day `time[].ooo_sec`, and an `(out of office)` row in the Hours CSV. Out of office is left out when you filter by `--repo`.

### Timesheet categories

`categories` in the JSON (and the "timesheet category" table in the Activity view) groups time by category: `{category, work_sec, meeting_sec, ooo_sec, total_sec}`, largest first. Map repos to categories with the `timesheet_categories` setting:

```bash
agentctl config set timesheet_categories.my-repo "Pricing (1006802)"
```

A repo with no entry is its own category. A meeting uses its own `category`, else its repo's category, else `Meetings (no category)`. A repo's work excludes its meeting time, which is counted under the meeting's category.

## Known gaps

Cursor and memory history are not imported. See [Parity](parity.md).
