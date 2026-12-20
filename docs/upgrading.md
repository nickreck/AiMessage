# Upgrading

## AiMessage is now called Guild

The app was called AiMessage and is now called **Guild**. There is nothing to migrate. The command is still `aimessage`, the data folder is still `~/.aimessage`, the environment variables are still `AIMESSAGE_*`, and the app is still `AiMessage.app`. Your sessions, commissions, settings, memory and Keychain secrets stay where they are. Update as usual with `aimessage update`.

## Upgrading from agentctl

AiMessage (now Guild) is the new name of agentctl. Your sessions, settings, to-dos and memory carry over on their own. Here is the whole move:

- Replace the old cask with the new one. Quit the old daemon first: the new app moves `~/.agentctl` to `~/.aimessage` on its first start (the database becomes `aimessage.db`, and `~/.agentctl` is left as a link to the new folder), and asks a still-running old daemon to quit before it does.

  ```bash
  agentctl quit                    # the old command; stops the old daemon
  brew uninstall --cask agentctl   # removes the old app, keeps your data
  brew untap nickreck/agentctl     # the tap had the old repository's name
  brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
  brew install --cask nickreck/aimessage/aimessage
  aimessage setup
  ```

  From then on `aimessage update` upgrades it.
- Memory wiring is redone: the old hooks, status line, Grok hook file and `agentctl-memory` server in `~/.claude` and `~/.grok` are replaced by the new ones. Other hooks and servers are left alone.
- The command is now `aimessage`. The environment variables are `AIMESSAGE_*`; the old `AGENTCTL_*` names are still read.
- Not carried over: macOS permissions granted to the old app (Screen Recording, Accessibility, notifications) and the app's own window preferences, because the app has a new identity.
