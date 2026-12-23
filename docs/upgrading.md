# Upgrading

## Update Guild

Run:

```bash
guild update
```

It runs `brew upgrade --cask nickreck/guild/guild` and restarts the daemon, so the app, the command line and the daemon move to the new version together. Your sessions, commissions, to-dos, settings, budgets and memory live in `~/.guild` and are kept.

If you installed with Homebrew by hand, `brew upgrade --cask nickreck/guild/guild` does the same, and `guild setup` afterwards re-wires memory for your agents. It leaves other hooks and servers alone.

## Check it worked

```bash
guild doctor
```

It reports which agents are installed and signed in, whether memory is wired and whether the daemon is running.

## Try a pull request's build first

Every pull request gets a preview build that installs as its own app with its own data folder (`~/.guild-preview`), so it never touches your real data. See [Releasing](releasing.md#pr-previews).

## What an update does not carry over

macOS permissions (Screen Recording, Accessibility, notifications) belong to the app. A preview build is a separate app, so grant them to it once.
