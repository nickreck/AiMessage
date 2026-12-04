# agentctl

Terminal harness for Claude Code and Grok Build. Each session gets its own Git worktree, keeps running under tmux when the dashboard closes, and records provider-reported usage without presenting missing spend as zero.

## Install with Homebrew

This repository is the Homebrew tap. After it is pushed to GitHub:

```bash
brew tap nickreck/agentctl https://github.com/nickreck/agentctl
brew install --HEAD nickreck/agentctl/agentctl
```

`brew install --HEAD` builds the latest `master` commit. After later pushes:

```bash
brew upgrade --fetch nickreck/agentctl/agentctl
```

Remove it with `brew uninstall agentctl`. The tap remains until `brew untap nickreck/agentctl`.

The formula depends on Go at build time and tmux at run time. Claude Code and the Grok Build CLI stay separate:

```bash
brew install --cask claude-code grok-build
```

If the GitHub owner or repository name differs, change `homepage` and `head` in `Formula/agentctl.rb` before tapping.

## Run

```bash
agentctl
agentctl setup
agentctl doctor
agentctl version
```

The first launch opens setup before the dashboard. It asks for the folder that contains your git repositories, checks git, tmux, and the agent CLIs, and can install anything missing with Homebrew. It then offers to sign in to `gh`, Claude Code, and Grok, and asks which key preset to use. Quit midway with ctrl+c and the wizard comes back next time. `agentctl setup` runs it again later.

Arrow keys move, Enter chooses, and Esc goes back. Press `?` on a menu, or F1 from anywhere, for the help screen. `,` opens settings, where the repositories folder and every key binding can be changed. The mouse wheel moves through lists, and a click chooses a row. ctrl+c always quits.

New sessions are set up on one form: repository, branch, model, and name. The model list is grouped by agent and shows every model each installed CLI reports. Claude Code's list comes from the aliases in `claude --help`, and Grok's comes from `grok models`. "Other model…" accepts any name the CLI takes. The form starts on the model you used last.

Agents run in tmux sessions styled to match your terminal's colors. The session screen shows the agent's live output. ctrl+o attaches full screen, and ctrl+b d comes back to agentctl.

State lives in `~/.agentctl`: the SQLite database, worktrees, session logs, `settings.json`, and an optional `pricing.json`. Copy `internal/usage/default.json` there to add model rates. Records priced from that file are marked estimated and keep the pricing version. Provider-reported Claude and Grok costs are also labeled estimated. Missing usage stays unavailable.

`settings.json` stores only the keys you changed. `default_provider` and `default_model` hold the last model you picked. `preset` is `standard` (arrows and vim keys) or `simple` (arrows and ctrl shortcuts):

```json
{
  "version": 1,
  "setup_complete": true,
  "repos_dir": "/Users/you/code",
  "default_provider": "claude",
  "default_model": "opus",
  "preset": "standard",
  "keys": {
    "new": ["ctrl+n"]
  }
}
```

Standard dashboard keys are `n` new, Enter open, `s` stop, `a` archive, `x` delete, `c` costs, `A` archived, `r` refresh, `,` settings, `?` help, and `q` quit. In a session, Enter sends, ctrl+g opens lazygit, ctrl+n opens Neovim, and ctrl+p starts a pull request, and ctrl+o opens the agent full screen. The help screen lists the keys that are active after any changes.

## Providers

See `docs/providers.md` for the command flags and usage signals checked on this machine.
