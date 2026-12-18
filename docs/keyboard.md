# Keyboard cheat sheet

The Mac app is built to be driven from the keyboard. These are the defaults. Every one can be changed in Settings, Keys, and the full table is in [Settings](settings.md#keymap).

Single keys work when the session list has focus. A work item is a row in the same list: `j` and `k`, `cmd+[` and `cmd+]`, and `cmd+1` to `cmd+9` walk its rows and the sessions nested under it. On the autonomy slider (Plan Work, a work page, Settings) the left and right arrows, or `h` and `l`, change the level while the slider has focus. Combinations with `cmd`, `ctrl` or `shift+cmd` work everywhere.

## The five you need

| Key | Does |
| --- | --- |
| `n` or `cmd+n` | New session |
| `cmd+k` | Go to or do anything (the palette) |
| `cmd+]` and `cmd+[` | Next and previous session |
| `shift+cmd+e` | Switch the session between chat and terminal |
| `?` | Show every key |

## Sessions

| Key | Does |
| --- | --- |
| `n` / `N` | New session / new session in the background |
| `a` or `shift+cmd+k` | [Quick task](sessions.md#quick-mode): describe a problem, attach screenshots, run it in the background |
| `w` or `shift+cmd+l` | [Plan work](work.md): give a manager an objective and an autonomy level |
| `v` | Compare Claude and Grok on one prompt |
| (Work menu) | Cost Cap...: set this work item's own cost cap. It has no key, and neither do Pause, Resume and Restart |
| (Session menu) | Open Manager and Worker Side by Side: the open work item's two chats next to each other. It has no key; the toolbar split button flips a pair between side by side and one at a time |
| `Enter` or `l` | Open the highlighted session or work item |
| `e` | Rename |
| `c` | Change model (not offered for a work item's manager or worker) |
| `f` | Retry a stopped session |
| `x` | Close |
| `p` or `shift+cmd+g` | Ship: commit, push, open a pull request |
| `shift+cmd+e` | Chat or terminal |
| `ctrl+\` | Leave a terminal and go back to the list |

## Panels

| Key | Opens |
| --- | --- |
| `d` | [To-dos](todos.md). Inside the sheet: `w` plans the highlighted to-do as work, `n` new, `e` edit, `r` run, `p` priority, `t` tag, `o` repo, `space` done |
| `t` | [Analytics](analytics.md) |
| `h` | History of closed sessions |
| `m` | Memory search |
| `u` / `b` | Usage / budget |
| `s` or `cmd+,` | Settings |
| `shift+cmd+o` | Doctor |
| `\` or `cmd+\` | Show or hide the session list |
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
