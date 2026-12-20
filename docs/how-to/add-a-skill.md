# Add a skill

A skill gives agents something beyond the code: how to query your database, or how to look at a cloud account. It bundles instructions, tool servers and references to credentials kept in your Mac's Keychain. This guide adds one. For every field and rule, see [Skills](../skills.md).

## Before you start

Decide two things:

- **Read-only or not.** A read-only skill promises its tools cannot change anything outside the session. Only read-only skills can be given to the master and the inspectors. Guild cannot check the promise for you, so give a read-only skill a read-only credential (a database user that can only read).
- **Which projects.** A skill is available to every project or only to the repositories you name.

## In the Mac app

Open **Settings, Skills** and choose **Add a skill**:

- **Import from a folder or .zip** if you already have a Claude Code skill (a folder with a `SKILL.md`) or a plugin. The files are copied.
- **Write a skill** to type the instructions yourself, as one or more pieces of markdown.
- **Add a tool server** for a skill that is only an MCP server: a command with its arguments, or a web address.

Give it a name, a description, its projects and whether it is read-only. To give it a credential, use **Add a credential** and enter the value. The value goes into the Keychain and is never shown again. A skill that is missing a credential is marked "Needs a credential" in orange, and a session with it will not start until you set it.

## From the command line

Import instructions you already have:

```bash
aimessage skill import ~/Downloads/pg-skill --id pg --project api --read-only
```

Or add a skill around a tool server. Write the server in Claude's `--mcp-config` shape, with a reference to the secret instead of the value:

```json
{"mcpServers": {"pg": {"command": "pg-mcp", "args": ["--ro"], "env": {"PGPASSWORD": "keychain:replica-password"}}}}
```

```bash
aimessage skill add prod-db "Production database (read replica)" \
  --description "Query the read replica with the pg tools." \
  --project api --read-only --mcp pg.json
```

Then store the secret. The value is read from standard input, so it never appears on a command line:

```bash
echo -n 'the-password' | aimessage skill secret set prod-db replica-password
aimessage skill list
```

A reference can also be `env:NAME`, which is read from the daemon's environment when a session starts.

## Let the master use it

In a commission, the master chooses which skills each piece needs, from the ones the project allows. Only that piece's journeyman gets them, and its inspector gets the read-only ones among them. Request pages show the skills each errand uses as small chips, with a lock on read-only ones.

Two things to know:

- **A write skill needs your approval.** A plan in which any piece uses a skill that is not read-only always asks you before building starts, whatever the How involved position. The approval reads "This plan gives journeymen access to:" and names the skills.
- **A skill can raise a piece's grade.** In the app pick the facts of the grading rubric the skill can reach or change (stored as `risk`), so a piece that uses it is routed to a stronger journeyman. For example, a production database with write access deserves `changes_stored_data_or_schema`. The table of [recommended risk facts](../skills.md#recommended-risk-facts) covers the common cases.

## Remove a skill

Use the trash can in **Settings, Skills**, or:

```bash
aimessage skill rm prod-db
```

This also deletes the skill's files and its Keychain items. While an open session uses the skill, nothing is removed.
