# Upgrading

## Upgrading from AiMessage

The app was called AiMessage and is now called **Guild**, and everything took the new name: the command is `guild`, the data folder is `~/.guild`, the environment variables are `GUILD_*`, the app is `Guild.app` and the Homebrew cask is `guild` in the tap `nickreck/guild`. Your sessions, commissions, to-dos, settings and memory carry over.

There are two ways to move.

**Let Guild do it.** Install Guild and open it. On its first start it moves `~/.aimessage` to `~/.guild`, renames the database, points the stored worktree paths at the new folder, asks a still-running old daemon to quit first, and leaves `~/.aimessage` as a link to the new folder for agents that are still running. Its settings (window sizes, key style) are copied from the old app, and each skill secret in the Keychain is copied to its new name the first time it is used. Then run `guild setup`: it replaces the old memory hooks and MCP server in `~/.claude` and `~/.grok` with the new ones. Other hooks and servers are left alone.

**Run the script.** [`scripts/migrate-to-guild.sh`](https://github.com/nickreck/Guild/blob/master/scripts/migrate-to-guild.sh) does the same and more, with a backup first: it also renames your repository checkout (`~/gh/aimessage` to `~/gh/guild`), repairs its git worktrees, updates the repository name in your history and to-dos, moves the memory project to the repository's new address, swaps the Homebrew cask and runs `guild setup`. Run it from a normal Terminal, not from inside a session, because it stops the daemon:

```bash
DRY_RUN=1 scripts/migrate-to-guild.sh   # print the plan, change nothing
scripts/migrate-to-guild.sh             # do it; a log goes to ~/.guild-migration.log
```

Do not use `brew uninstall --zap` on the old cask: it deletes the data folder.

Not carried over: macOS permissions granted to the old app (Screen Recording, Accessibility, notifications). Grant them to Guild once.

## Upgrading from agentctl

Guild is the new name of agentctl. Your sessions, settings, to-dos and memory carry over on their own. Here is the whole move:

- Replace the old cask with the new one. Quit the old daemon first: Guild moves `~/.agentctl` to `~/.guild` on its first start (the database becomes `guild.db`, and `~/.agentctl` is left as a link to the new folder), and asks a still-running old daemon to quit before it does.

  ```bash
  agentctl quit                    # the old command; stops the old daemon
  brew uninstall --cask agentctl   # removes the old app, keeps your data
  brew untap nickreck/agentctl     # the tap had the old repository's name
  brew tap nickreck/guild https://github.com/nickreck/Guild
  brew install --cask nickreck/guild/guild
  guild setup
  ```

  From then on `guild update` upgrades it.
- Memory wiring is redone: the old hooks, status line, Grok hook file and `agentctl-memory` server in `~/.claude` and `~/.grok` are replaced by the new ones. Other hooks and servers are left alone.
- The command is now `guild`. The environment variables are `GUILD_*`; the old `AGENTCTL_*` and `AIMESSAGE_*` names are still read.
- Not carried over: macOS permissions granted to the old app (Screen Recording, Accessibility, notifications) and the app's own window preferences, because the app has a new identity.
