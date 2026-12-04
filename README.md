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
agentctl doctor
agentctl version
```

State lives in `~/.agentctl`: the SQLite database, worktrees, session logs, and an optional `pricing.json`. Copy `internal/usage/default.json` there to add model rates. Records priced from that file are marked estimated and keep the pricing version. Provider-reported Claude and Grok costs are also labeled estimated. Missing usage stays unavailable.

## Providers

See `docs/providers.md` for the command flags and usage signals checked on this machine.
