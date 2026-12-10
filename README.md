# agentctl

Terminal harness for Cursor Agent, Grok Build, and Claude Code. Each session gets its own Git worktree, keeps running under tmux when the dashboard closes, and records provider-reported usage without presenting missing spend as zero.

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
curl https://cursor.com/install -fsS | bash   # cursor-agent
```

`cursor-agent` lists every model your account has enabled in the app's model settings. The `grok` CLI lists only the models its own service offers.

If the GitHub owner or repository name differs, change `homepage` and `head` in `Formula/agentctl.rb` before tapping.

## Run

```bash
agentctl
agentctl setup
agentctl doctor
agentctl version
```

The first launch opens setup before the dashboard. It asks for the folder that contains your git repositories, checks git, tmux, and the agent CLIs, and can install anything missing with Homebrew. It then offers to sign in to `gh`, Cursor Agent, Grok, and Claude Code, and asks which key preset to use. Quit midway with ctrl+c and the wizard comes back next time. `agentctl setup` runs it again later.

Arrow keys move. On the standard preset, j and k do too, g g and G jump to the ends, and ctrl+d and ctrl+u move half a page. Enter chooses, l opens a row, and Esc goes back. Press `?` on a menu, or F1 from anywhere, for the help screen. `,` opens settings, where the repositories folder and every key binding can be changed. The mouse wheel moves through lists, and a click chooses a row. ctrl+c always quits.

A new session takes two steps. Pick a repository from a searchable list, then describe the work in a few words and press Enter. That text names the session and its branch. The model and branch start with sensible choices: the model you used last, and a new branch from the default branch. Arrow down to change either one. The model list shows only agents that are installed and signed in. An agent that is installed but signed out gets a "Sign in to…" entry that runs its login and then reloads the list. Cursor Agent's models come from `cursor-agent models`. Claude Code's models come from the aliases in `claude --help`. "Other model…" accepts any id the CLI takes. The `grok` CLI is not listed, because it only offers grok-4.7, which Cursor Agent already includes.

Enter opens a session. The agent's terminal uses the same panels and colors as the rest of agentctl. Esc leaves the message line so j and k scroll it, and i types again. ctrl+o opens that terminal full screen, and ctrl+b d returns. q and ctrl+c leave agentctl without stopping agents. The dashboard shows Working while the agent is iterating and Waiting when it needs you. s closes a waiting agent; a working agent asks before it closes.

State lives in `~/.agentctl`: the SQLite database, worktrees, session logs, `settings.json`, and an optional `pricing.json`. Copy `internal/usage/default.json` there to add model rates. Records priced from that file are marked estimated and keep the pricing version. Provider-reported Claude and Grok costs are also labeled estimated. Missing usage stays unavailable.

`settings.json` stores only the keys you changed. `default_provider` and `default_model` hold the last model you picked. `preset` is `standard` (arrows, vim motions, and letter shortcuts) or `simple` (arrows and ctrl shortcuts):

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

Standard dashboard keys are j and k to move, g g and G to jump, l or Enter to open, `n` new, `s` close, `a` archive, `x` delete, `c` costs, `A` archived, `r` refresh, `,` settings, `?` help, and `q` quit. The help screen lists the keys that are active after any changes.

## Providers

See `docs/providers.md` for the command flags and usage signals checked on this machine.
