# To-dos

A to-do list that can start agents. Write down what needs doing, then press one button to hand it to a session. Merge the pull request and the to-do ticks itself.

## The 30-second version

1. Press `d` (or click the checklist icon) to open To-dos.
2. Press `n`, type what needs doing, and click through. **Create & Run** starts a session on it right away.
3. Merge the session's pull request. The to-do finishes itself.

## The list

Open it with `d` or `shift+cmd+d`. Each row shows a priority (`!!!` high, `!!` medium, `!` low), the project and tags. Every open to-do offers two ways to start work: **Run as errand** (an agent works on it) and **Plan as commission…** (a master plans it first). Both are buttons on the row and items in its context menu.

| Do this | How |
| --- | --- |
| Narrow to one project | The **Repository** menu, or `o` |
| Narrow by tag | Click a tag chip, or `t` |
| Search | `/` |
| Move | `j` / `k` |
| Run as errand | `Enter` (or `r`), the play button, or **Run as errand** in the context menu. The list stays open |
| Mark done / undo | `space` |
| Plan as commission | `w`, the clipboard button, or **Plan as commission…** in the context menu |
| Edit | `e` |
| Delete | `d` |
| Change priority | `p` |

Finished to-dos sink into a **Completed** group at the bottom. To-dos are local. GitHub issues are pulled in only when you click **Pull GitHub issues**.

## The new to-do wizard

`n` opens a three-step wizard.

1. **What.** A title, optional notes, and an optional prompt. **Run** sends the prompt to the agent. With no prompt, it sends the title and notes.
2. **Organize.** A repo, a priority, and tags. Pick an existing tag or type a new one.
3. **Review.** Check the summary, then **Create** to save it, or **Create & Run** to save it and start a session on it.

## Running a to-do as an errand

Run as errand starts a [quick session](sessions.md#quick-mode) in a fresh worktree on the to-do's repo and links the two. The agent works on its own and asks you at most two questions. The to-do then shows that errand's status, last commit and pull request. When the pull request merges, the errand is Done and the to-do finishes itself. To link a session you started some other way, use `aimessage todos link ID SESSION`.

## Planning a to-do as a commission

For a to-do that needs a plan first, press `w` on its row (or **Plan as commission…**). The New commission sheet opens with the to-do's prompt (or notes) as the request and its repo as the project filled in, so you only pick how involved you want to be, the master and the budget. When the commission is created the to-do links to it and its row shows a "Commission: title, stage" line. Click it to open the commission's page.

Closing the work item, or the manager completing it, finishes the to-do. Cancelling the work leaves the to-do open, because nothing was done. As everywhere in to-dos, nothing is synced anywhere: the link lives only on this machine. See [Structured work](work.md).

## From the command line

```bash
aimessage todos ls                       # this repo's open to-dos, highest priority first
aimessage todos add "retry flaky login test"
aimessage todos add --tag bug "crash on empty repo"
aimessage todos pri 3a1f 3               # 0 none, 1 low, 2 medium, 3 high
aimessage todos run 3a1f                 # start a session on it
aimessage todos done 3a1f
aimessage todos --all --tag bug ls       # every repo, only #bug
```

`--repo NAME` picks another repo and `--all` lists every repo's. The full list of subcommands is in the [command line reference](command-line.md).

## Related

- [Sessions](sessions.md): what Run starts.
- [Structured work](work.md): what Plan as work starts.
- [Analytics](analytics.md): to-dos created, finished and time to finish.
- [Daemon API](api.md): `/v1/todos`.
