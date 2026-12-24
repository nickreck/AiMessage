# Security policy

## Supported versions

Guild ships often, and fixes go out only in the latest release. Update with `brew upgrade --cask guild` before you report something, and check that it still happens.

| Version | Supported |
| --- | --- |
| Latest release | Yes |
| Anything older | No |

## Reporting a vulnerability

**Please don't open a public issue, pull request or discussion for a security problem.**

Report it privately through GitHub instead: on the repository's **Security** tab, choose **Report a vulnerability** (https://github.com/nickreck/Guild/security/advisories/new). Only the maintainers can see the report.

Please include:

- what the problem is and what an attacker could do with it;
- the Guild version (`guild --version`) and your macOS version;
- the steps to reproduce it, with a proof of concept if you have one;
- whether it affects the Mac app, the `guild` CLI and daemon, or the cloud sync service.

## What happens next

- We reply within 7 days to say we got the report.
- We confirm the problem, decide how serious it is and keep you updated while we fix it.
- The fix ships in a new release. Then we publish a GitHub security advisory and give you credit, unless you'd rather not be named.

Please give us a reasonable amount of time to release a fix before you tell anyone else about the problem.

## Scope

In scope:

- the Mac app, the `guild` CLI and the local daemon (including its API);
- Guild's cloud sync (`internal/cloudsync`) and the cloud contract it shares (`cloudapi`);
- the Homebrew cask and the release pipeline.

Examples: a way around the read-only or sandbox limits Guild puts on agents, a daemon API route anyone can call without the right access, cloud sync that lets an account read or change a repo it can't access on GitHub, leaked tokens or Keychain secrets, or a shared rubric or skill that runs without its owner's approval.

Out of scope:

- behaviour that [docs/cloud-sync.md](docs/cloud-sync.md#security-model) describes as designed, for example a teammate with write access to a synced repo answering your sessions' permission prompts;
- bugs in Claude Code, Grok or other agents and tools that Guild runs but doesn't ship;
- the missing rate limiting on the cloud service, which the docs already list as a known gap;
- attacks that need an attacker who already controls your Mac or your GitHub account.

When you test, use only your own accounts, repos and Macs. Don't access other people's data, and don't run denial-of-service tests against the hosted cloud service.
