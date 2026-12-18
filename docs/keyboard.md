# Keyboard cheat sheet

The Mac app is built to be driven from the keyboard. These are the defaults. Every one can be changed in Settings, Keys, and the full table is in [Settings](settings.md#keymap).

Single keys work when the sidebar has focus. Home, Needs you, Projects, History and each request in progress are the items of one list (the Factory view's icon rail, or its full sidebar): `j` and `k`, `cmd+[` and `cmd+]`, and `cmd+1` to `cmd+9` walk them (in the Developer view the same keys walk the session list instead). The page follows the highlighted row; `Enter` opens a request for typing. On Home and a request page, typing in a text box is never taken for a list key. On the involvement slider (New request, a request page, Settings) the left and right arrows, or `h` and `l`, change the level while the slider has focus. Combinations with `cmd`, `ctrl` or `shift+cmd` work everywhere.

## The five you need

| Key | Does |
| --- | --- |
| `n` or `cmd+n` | New request |
| `cmd+k` | Go to or do anything (the palette) |
| `cmd+]` and `cmd+[` | Next and previous row of the sidebar |
| `shift+cmd+u` | Switch between the Factory and Developer views |
| `?` | Show every key |

## Requests

| Key | Does |
| --- | --- |
| `n` or `cmd+n` | [New request](work.md): describe what you want; the Fast lane switch skips planning for a small fix |
| `Enter` or `l` | Open the highlighted row |
| `cmd+1` to `cmd+9` | Jump to that row: Home, Needs you, your requests, Projects, Spend |
| (request menu) | Pause or resume, Budget, Restart an agent, Open in developer view, Cancel, Close. They have no keys |

## Developer view

These work in the Developer view (`shift+cmd+u`, the switch in the window header, View, Switch to Developer View, or Settings, General, View). There `n` starts a session instead of a request.

| Key | Does |
| --- | --- |
| `shift+cmd+u` | Switch to the Factory view |
| `n` or `cmd+n` | New session |
| `N` or `shift+cmd+n` | New session in the background |
| `a` or `shift+cmd+k` | Quick task |
| `v` | Compare Claude and Grok on one prompt |
| `e` | Rename the highlighted session |
| `c` | Change model (not offered for a request's planner or builder) |
| `f` | Retry a stopped session |
| `x` | Close |
| `p` or `shift+cmd+g` | Ship: commit, push, open a pull request |
| `shift+cmd+e` | Chat or terminal |
| `ctrl+\` | Leave a terminal and go back to the list |
| (Developer menu) | Open Planner and Builder Side by Side: a request's two chats next to each other. It has no key; the toolbar split button flips a pair between side by side and one at a time |

## Panels

| Key | Opens |
| --- | --- |
| `d` | [To-dos](todos.md). Inside the sheet: `w` makes the highlighted to-do a request, `n` new, `e` edit, `r` run, `p` priority, `t` tag, `o` repo, `space` done |
| `t` | [Analytics](analytics.md) |
| `h` | History of closed sessions |
| `m` | Memory search |
| `u` / `b` | Usage / budget |
| `s` or `cmd+,` | Settings |
| `shift+cmd+o` | Doctor |
| `\` or `cmd+\` | Developer view: show or hide the sidebar. Factory view: switch between the icon rail and the full sidebar |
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
