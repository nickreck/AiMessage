# Keyboard cheat sheet

The Mac app is built to be driven from the keyboard. These are the defaults. Every one can be changed in Settings, Keys, and the full table is in [Settings](settings.md#keymap).

Single keys work when no text box has focus. The rows of the work page and the bar are one list of jobs and tasks: the arrow keys, `j` and `k`, `cmd+[` and `cmd+]`, and `cmd+1` to `cmd+9` walk them, and `Esc` clears the search. The page follows the highlighted row; `Enter` opens it. A focused text box (the start box, search, a job's message box, an agent's composer) keeps its keys; `Esc` leaves it. On the involvement slider (New job, a job's page, Settings) the left and right arrows, or `h` and `l`, change the level while the slider has focus. Combinations with `cmd`, `ctrl` or `shift+cmd` work everywhere.

## The five you need

| Key | Does |
| --- | --- |
| `n` or `cmd+n` | New task |
| `shift+cmd+j` | New job |
| `cmd+k` | Go to or do anything (the palette) |
| `cmd+]` and `cmd+[` | Next and previous job or task |
| `?` | Show every key |

## Starting work

The New menu (on the work page, and in the bar while something is open) and File, New have all five.

| Key | Does |
| --- | --- |
| `shift+cmd+j` | [New job](work.md): describe what you want; a planner plans it, then it is built, reviewed and tested |
| `n` or `cmd+n` | New task: one agent works on it straight away |
| `N` or `shift+cmd+n` | New task in the background |
| `a` or `shift+cmd+k` | Quick task |
| `v` | Compare Claude and Grok on one prompt |

## Jobs and tasks

| Key | Does |
| --- | --- |
| `Enter` or `l` | Open the highlighted row |
| `cmd+1` to `cmd+9` | Jump to that row of the list |
| `e` | Rename the highlighted task |
| `c` | Change model (not offered for a job's planner or builder) |
| `f` | Retry a stopped task |
| `x` | Close |
| `p` or `shift+cmd+g` | Ship: commit, push, open a pull request |
| `shift+cmd+e` | Chat or terminal |
| `ctrl+\` | Leave a chat or terminal and go back to its overview |
| (job menu) | Pause or resume, Budget, Restart an agent, Open session, Cancel, Close. They have no keys |
| (job menu, Open session) | Planner and builder side by side: a job's two chats next to each other. It has no key; the toolbar split button (or Task, Show Tasks Side by Side) flips a pair between side by side and one at a time |

## Panels

| Key | Opens |
| --- | --- |
| `d` | [To-dos](todos.md). Inside the sheet: `Enter` (or `r`) runs the highlighted to-do as a task, `w` plans it as a job, `n` new, `e` edit, `p` priority, `t` tag, `o` project, `space` done |
| `t` | [Analytics](analytics.md) |
| `h` | History of closed tasks |
| `m` | Memory search |
| `u` / `b` | Usage / budget |
| `s` or `cmd+,` | Settings |
| `shift+cmd+o` | Doctor |
| `\` or `cmd+\` | Go to the work page, with every job and task |
| `r` | Refresh from the daemon |

## Moving around

| Key | Does |
| --- | --- |
| `j` / `k` or arrows | Down / up |
| `gg` / `G` | Top / bottom |
| `ctrl+d` / `ctrl+u` | Half a page down / up |
| `/` | Search the list you are in |
| `Enter` | Pick |
| `Esc` | Back one step, or close |

## Click anything with the keyboard

Press `;`. Every button, tab, toggle and row gets a yellow label. Type a label to click that control. `Esc` cancels.

## Text boxes use Vim

Every text box opens in insert mode, so typing just works. `Esc` goes to normal mode (`h j k l w b e 0 $`, `d c y` with motions, `u`, `.`, and visual `v` / `V`). You can turn this off or remap it in Settings, Keys. See [Keyboard only](settings.md#keyboard-only).
