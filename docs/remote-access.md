# Remote access

Check on Guild from your iPhone: see what needs you, answer the master's questions, approve or reject a plan, chat with a session, and start a commission or an errand. The phone talks straight to your Mac. There is no cloud service in between.

Remote access is **off by default**. Nothing listens on the network until you turn it on.

## Set it up

1. On the Mac, open **Settings > Remote access** and turn it on. If the list of allowed GitHub accounts is empty, Guild uses the account you are logged in with in `gh`. If `gh` is not logged in, you get "Log in to GitHub with gh first": run `gh auth login` and try again.
2. Build the phone app from `apps/ios/GuildMobile.xcodeproj` in Xcode (`scripts/test-ios.sh` runs its tests).
3. On the phone, sign in with GitHub, then pair with your Mac.

### Sign in with GitHub

The phone proves it is you with a GitHub sign-in. Guild checks it against the accounts you allowed, so a stolen pairing alone is not enough.

- **Sign in with GitHub** uses GitHub's device flow: the app shows a short code and opens GitHub, where you enter it. It asks GitHub for no permissions. The button appears only when the app knows your GitHub OAuth App (see below).
- **Use a token instead** lets you paste a GitHub personal access token. Create one with **no scopes at all**. Never use a token with `repo`, admin or any other scope.

The phone sends this GitHub token to your Mac with every request, and the Mac asks GitHub who it belongs to. That is why it should carry no permissions. The token is kept in the iPhone Keychain.

### Register the GitHub OAuth App (once)

1. On GitHub open **Settings > Developer settings > OAuth Apps > New OAuth App**.
2. Give it any name. Any homepage and callback URL will do; the device flow does not use them.
3. Tick **Enable Device Flow** and save.
4. Copy the client id. It is public, not a secret.
5. In `apps/ios/GuildMobile/Info.plist` set `GuildGitHubClientID` to it, and rebuild. Keep this change local: do not commit it.

Until then, "Use a token instead" works.

### Pair the phone

1. On the Mac, in **Settings > Remote access**, choose **Pair a phone**. A QR code appears. It is good for 5 minutes and works once.
2. On the phone, open the Pair screen and scan the QR code, paste the link, or open the `guild://` link. Each way asks **Pair with this Mac?** before anything is sent.
3. Tap Connect.

**Pair only with a code you just made on your own Mac.** Never connect from a link or QR code someone else sends you. A phone pairs with one Mac; Forget removes the pairing.

## Reaching your Mac

The phone connects straight to the Mac, so both must be on a network that can reach each other:

- **Home or office Wi-Fi (LAN).** The pairing link carries the Mac's name (`name.local`) and its addresses. Guild tries them in order.
- **Tailscale.** Install it on both and the link works from anywhere; the Mac's Tailscale address is included automatically.

Under **Connection details** you can change the port (default 7787) and press Apply. If the port is taken, the pane says so and Guild keeps running.

## Devices and revoking

The pane lists every paired phone with its GitHub account and when it was last seen. **Revoke** cuts a phone off at once, including anything it has open. You can't remove the last allowed GitHub account. Changing the allowed accounts takes effect straight away.

## Security model

- **Off by default.** The listener starts only when you turn it on, and stops when you turn it off.
- **Encrypted, and pinned.** The Mac makes its own certificate (kept in `~/.guild/remote/`, readable only by you). The pairing link carries the certificate's fingerprint, and the phone trusts only a server with that exact certificate. It never falls back to the system's trust.
- **Device token.** Pairing gives the phone a random token. The Mac stores only a hash of it. Revoking a device invalidates it.
- **GitHub sign-in, fail closed.** Every request must also carry a GitHub token whose account is on the allowed list and is the account the phone paired with. Guild caches a successful check for 5 minutes. If GitHub cannot be reached and there is no cached success, the request is refused (the phone says "Your Mac can't reach GitHub right now"). Open event streams are checked again every 5 minutes.
- **Short pairing codes.** A code is single use, lasts 5 minutes, and is used up after 5 failed attempts.
- **Allowlist.** Only the routes a phone needs are served (see [Daemon API](api.md#remote-access)). Everything else, including settings, tools and anything agents use, is not reachable remotely.

A phone has the same rights as the Mac app on those routes: it can approve a plan or start an agent that edits your code. Allow only accounts you trust.

## Not in version 1

- A team hub, shared work across people, or checks of GitHub organisation membership.
- Running agents in the cloud.
- Push notifications. The app updates while it is open.
- A terminal on the phone.
- Settings, tools, skills and budget from the phone.
- iPad layout, TestFlight or App Store builds.
- Command line for remote access.
