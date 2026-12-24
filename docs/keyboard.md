# Keyboard cheat sheet

The Mac app is built to be driven from the keyboard. Its keys follow Vim. These are the defaults. Every one can be changed in Settings, Keys, and the full table is in [Settings](settings.md#keymap).

Single keys work when no text box has focus. The rows of the work page and the bar are one list of commissions and errands: the arrow keys, `j` and `k`, `gt` and `gT`, and `cmd+1` to `cmd+9` walk them, and `Esc` clears the search. The page follows the highlighted row; `Enter` or `l` opens it. A focused text box (the start box, search, a commission's message box, an agent's composer) keeps its keys; `Esc` leaves it. On a dial (New commission, a commission's page) or the default-involvement slider in Settings, the left and right arrows, or `h` and `l`, change the value while it has focus. Combinations with `cmd`, `ctrl` or `shift+cmd` work everywhere, and they are the same in both key styles.

**Two keys in a row** make one command, as in Vim: `gg`, `gt`, `dd`, `cw`, `ga`. The first key (`g`, `d`, `c`) does nothing on its own; it waits a moment for the second. `:` opens the palette, unless you type `q` straight after it: `:q` quits.

**Classic keys.** If you prefer one letter per command (`n` new errand, `t` analytics, `x` close, `q` quit), pick Classic at the top of Settings, Keys. The keys you changed yourself stay as you set them in either style. The command-line tool reads the same two presets, so its keys match the app's.

**Domain experts** (Settings, General, How you work) see no key hints: the hint bar, tooltips, the palette and the Keys tab hide them. Every key below still works for them.

## The five you need

| Key | Does |
| --- | --- |
| `o` or `cmd+n` | New errand |
| `O` or `shift+cmd+j` | New commission |
| `:` or `cmd+k` | Go to or do anything (the palette) |
| `gt` and `gT` (`cmd+]` and `cmd+[`) | Next and previous commission or errand |
| `?` | Show every key |

## Starting work

The work page has three start buttons: **New commission** (a commission), **Quick errand** (a quick errand with the project and model you pick) and **Mend a PR**. The bar shows the same three in one menu while something is open. File, New and the palette have those plus the three below that left the buttons. Mend a PR has no key.

| Key | Does |
| --- | --- |
| `O` or `shift+cmd+j` | [New commission](work.md): describe what you want; a master plans it, then it is built, reviewed and tested |
| `o` or `cmd+n` | New errand: one agent works on it straight away |
| `shift+cmd+n` | New errand in the background |
| `shift+cmd+k` | Quick errand |
| `alt+cmd+n` | Compare Claude and Grok on one prompt |
| `i` | Start typing in the start box |

## Commissions and errands

| Key | Does |
| --- | --- |
| `Enter` or `l` | Open the highlighted row |
| `h` | Back out of an errand's page to the work page (on a commission's page, `cmd+\`) |
| `gt` / `gT` | Next / previous commission or errand |
| `cmd+1` to `cmd+9` | Jump to that row of the list |
| `cw` | Rename the highlighted errand |
| `shift+cmd+m` | Change model (offered for a commission's master, which can only switch between Claude models; not for builders or reviewers) |
| `.` | Retry a stopped errand |
| `dd` | Close the highlighted errand |
| `p` or `shift+cmd+g` | Ship: commit, push, open a pull request |
| `ctrl+\` | Leave a chat or terminal and go back to its overview |
| (commission menu) | Pause or resume, Budget, Restart an agent, Open session, Cancel, Close. They have no keys |
| (commission menu, Open session) | Master and builder side by side: a commission's two chats next to each other. It has no key; the toolbar split button (or Errand, Show Errands Side by Side) flips a pair between side by side and one at a time |

## Panels

| Key | Opens |
| --- | --- |
| `ga` or `shift+cmd+t` | [Analytics](analytics.md) |
| `gd` or `shift+cmd+d` | [To-dos](todos.md). Inside the sheet: `Enter` (or `r`) runs the highlighted to-do as an errand, `w` plans it as a commission, `n` new, `e` edit, `p` priority, `t` tag, `o` project, `space` done |
| `gm` | Memory search |
| `gh` or `shift+cmd+y` | History of closed errands |
| `gs` or `cmd+,` | Settings |
| `gb` / `gu` | Budget / usage |
| `shift+cmd+o` | Doctor |
| `\` or `cmd+\` | Go to the work page, with every commission and errand |
| `alt+cmd+]` / `alt+cmd+[` | On a commission, jump to the next / previous section of its page (the Go menu has Next Section and Previous Section) |
| `r` | Refresh from the daemon |
| `!` | Report an issue |

## Moving around

| Key | Does |
| --- | --- |
| `j` / `k` or arrows | Down / up |
| `gg` / `G` | Top / bottom |
| `ctrl+d` / `ctrl+u` | Half a page down / up |
| `/` | Search the list you are in |
| `n` / `N` | Next / previous row that matches the search |
| `Enter` | Pick |
| `Esc` | Back one step, or close |

## Commands

| Key | Does |
| --- | --- |
| `:` | The palette (also `cmd+k`). Type `:q` in it, or `q` after the `:` that opened it, to quit |
| `:q` or `cmd+q` | Quit |
| `?` or `cmd+/` | Keyboard help |
| `;` | Key hints: label every control (below) |

## Click anything with the keyboard

Press `;`. Every button, tab, toggle and row gets a yellow label. Type a label to click that control. `Esc` cancels.

## Text boxes use Vim

Every text box opens in insert mode, so typing just works. `Esc` (or `ctrl+[`) goes to normal mode (`h j k l w b e 0 $`, `d c y` with motions, `u`, `.`, and visual `v` / `V`). You can turn this off or remap it in Settings, Keys. See [Keyboard only](settings.md#keyboard-only).

## The Classic keys

| Key | Does |
| --- | --- |
| `n` / `N` | New errand / new errand in the background |
| `a` | Quick errand |
| `v` | Compare |
| `e` / `c` / `f` / `x` | Rename / change model / retry / close |
| `t` / `d` / `m` / `h` / `s` | Analytics / to-dos / memory / history / settings |
| `b` / `u` | Budget / usage |
| `i` or `/` | Search |
| `q` | Quit |

Everything else (`j`, `k`, `gg`, `G`, `l`, `Enter`, `p`, `r`, `;`, `:`, `?`, `\` and every `cmd` key) is the same as Vim.
