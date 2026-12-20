# Skills

A skill gives a session something it can use beyond the code: how to query the database, or how to look at AWS. It bundles three things:

| Part | What it is | Where it lives |
| --- | --- | --- |
| Instructions | A Claude Code plugin: skills (`skills/<name>/SKILL.md`) and whatever scripts they use | `~/.aimessage/skills/<id>/plugin/` |
| Tools | MCP servers, in the shape of Claude's `--mcp-config` file | `mcp_servers` in the skill's settings entry |
| Credentials | References to secrets (a keychain item or an environment variable), never the values | `env` and the servers' `env` and `headers` |

The library is the `skills` setting; each entry is a skill. Add skills with the CLI (`aimessage skill ...`), the API (`/v1/skills`) or the Skills pane in the Mac app's Settings ([below](#managing-skills-in-the-app)).

## A skill's entry

```json
{
  "id": "prod-db",
  "name": "Production database (read replica)",
  "description": "Query the read replica with the pg tools.",
  "projects": ["api", "web"],
  "read_only": true,
  "plugin": true,
  "mcp_servers": {
    "pg": {"command": "pg-mcp", "args": ["--ro"], "env": {"PGPASSWORD": "keychain:replica-password"}}
  },
  "env": {"AWS_PROFILE_TOKEN": "env:AWS_TOKEN"},
  "allow_commands": ["./scripts/replica-query"],
  "risk": [],
  "created_at": "2026-12-18T10:00:00Z"
}
```

- `id` is a slug (lowercase letters, digits, dashes). It names the folder and the keychain service. Ids, names and MCP server names are unique across the library.
- `projects` is `["*"]` for every project, or repo names. A session in another project is refused the skill.
- `read_only` says the skill cannot change anything outside the session. See the rule below.
- `plugin` is true when the skill has a plugin folder (set by import).
- `mcp_servers` maps a server name to Claude's server shape: `command`, `args`, `env` for a stdio server; `type` (`http` or `sse`), `url`, `headers` for a remote one. A value in `env` or `headers` written as a secret reference is replaced by the secret when the session starts.
- `env` maps variable names of the agent process to secret references. A reference is required here: a literal value is refused. `PATH`, `HOME`, `SHELL`, `NODE_OPTIONS`, `LD_*`, `DYLD_*` and `AIMESSAGE_*` cannot be set.
- `allow_commands` are command prefixes the [read-only guard](sessions.md#read-only-sessions) may allow in a read-only session that has this skill, for the skill's scripts (like `readonly_allow_commands`, but only for sessions with the skill).
- `risk` is a list of fact ids of the grading rubric. An errand that uses the skill has those facts set to yes by code, which raises its grade. Saving a skill whose `risk` names a fact the grading rubric in force does not have is refused with every unknown id listed. See [Skills in a plan](#skills-in-a-plan).

## Importing the instructions

```bash
aimessage skill import ~/Downloads/pg-skill            # a skill folder (has SKILL.md)
aimessage skill import ~/skills --id team --read-only    # a folder of skills
aimessage skill import ./my-plugin.zip --id my-plugin    # a whole plugin, or a .zip of any of these
```

The files are copied into `~/.aimessage/skills/<id>/plugin/`, never linked, so the source can go. If the plugin has no `.claude-plugin/plugin.json`, a minimal one is written. A zip with an absolute path, a `..` path, a backslash or a symlink is refused, and a source over 50 MB or 5000 files is refused. Importing creates the skill entry; add servers and credentials with `skill add`, `PATCH /v1/skills/{id}` or the `skills` setting.

## Credentials

Settings, prompts, the ledger, logs and transcripts never hold a credential. A secret is written as a reference:

- `keychain:NAME` is a generic password in the macOS login Keychain, service `AiMessage skill <id>`, account `NAME`. Set it with `echo -n VALUE | aimessage skill secret set <id> NAME` (the value is read from standard input and handed to `security -i` on its input, so it never appears in a command line). Only names the skill refers to can be set. Nothing returns a value: `GET /v1/skills/{id}` shows `secrets: [{name, ref, set}]`.
- `env:NAME` is read from the daemon's environment when a session starts. Start the daemon with the variable set.

At launch the daemon resolves the references of the skills a session was given and puts the values in two places only: one per-session MCP config file (mode 0600, in the state folder, removed when the session closes) and the agent process's environment. A skill whose secret is not set stops the session from starting, with an error that names the missing secret.

The agent can of course read what its own tools and environment give it. Give a session only the credentials it needs, and prefer a read-only role (a database user that can only read).

## What a session gets

A session created with `skills: ["prod-db"]` (`sessions.CreateRequest.skills`) starts Claude with `--plugin-dir` for each skill that has a plugin, one `--mcp-config` file with the work server (when the session has one) and the skills' servers, the resolved `env` in its environment, and the skills' tools (`mcp__<server>__*`) allowed. The session row lists its `skills`.

## Read-only rule

The master, the inspector and any session with the read-only policy may only be given skills with `read_only: true`. A write skill is refused with an error, never silently dropped. For such a session the skills' MCP tools are added to its allow list and the skills' `allow_commands` to its guard; the guard, the deny rules and the sandbox are otherwise unchanged. Marking a skill read-only is your promise that its tools cannot change anything: Guild cannot check that for you, so give a read-only skill a read-only credential.

A read-only session's Bash runs in a sandbox, so a skill script that needs the network or writes outside the scratch checkout may fail there; the skill's MCP servers are not sandboxed that way.

## Managing skills in the app

Settings, Skills lists each skill with its name, what it is for, a Read-only badge, the projects it is available in and, in orange, "Needs a credential" when a credential it refers to has no value (a session with the skill will not start until it is set).

- **Add a skill, Import from a folder or .zip**: choose the folder or file, then give it a name, a description, the projects (every project, or some, by their display names), whether it is read-only and which facts of the grading rubric it can reach or change (stored in `risk`, for the master's skill picking). The files are copied.
- **Add a skill, Write a skill**: type the instructions yourself. Give the skill a name, a description and its projects, then one or more pieces of instructions, each with a title and markdown text. Each is saved as `plugin/skills/<title>/SKILL.md`; Claude Code needs a name and a description at the top, so the daemon adds them when your text has none. Edit (the pencil) shows the same pieces, saves only the ones you changed and removes the ones you delete. Other files in an imported skill's folder are never touched.
- **Add a tool server**: a skill with no files. Give the server a name and either a command with its arguments or a web address (`http`, or `sse`), then headers or environment values.
- **Edit** (the pencil): the same fields, and the tool servers' command, arguments, address, headers and environment. A value can be a credential reference such as `keychain:DB_PASSWORD`.
- **Credentials**: each `keychain:` reference shows Set or Not set, a field to enter or replace the value and a Remove button. The value is sent once and never shown again. Add a credential creates `keychain:NAME` in the skill's `env` and sets the value; `env:` references only say they are read from the environment. Credentials are kept in your Mac's Keychain.
- **Remove** (the trash can) asks first. While an open session uses the skill the app says so and nothing is removed.

Read-only skills can also be used by the master and inspector. Request pages show the skills each errand uses as small chips (a lock marks a read-only one), and a plan waiting for approval says which skills the journeymen get.

The same is available in the API: `GET /v1/skills/{id}/docs` lists the pieces, `PUT /v1/skills/{id}/docs/{name}` writes one (`{markdown, description?}`, name in lowercase letters, digits and dashes) and `DELETE` removes it. The first write gives a skill without files a plugin. The setup wizard has an optional Skills step with the same list.

## Commands

```text
aimessage skill list
aimessage skill add ID NAME [--description TEXT] [--project REPO]... [--read-only]
                            [--env VAR=keychain:NAME|env:NAME]... [--mcp FILE] [--allow-command CMD]...
aimessage skill import PATH [--id ID] [--name NAME] [--description TEXT] [--project REPO]... [--read-only]
aimessage skill rm ID
aimessage skill secret set ID NAME      # value on standard input
aimessage skill secret rm ID NAME
```

`--mcp FILE` reads Claude's `{"mcpServers": {...}}` file; write secret references in it, not values. `skill rm` also deletes the skill's files and keychain items, and answers 409 while an open session uses the skill.

## Skills in a plan

The master chooses, errand by errand, which skills the journeyman needs. It never gets to use a skill the project does not allow.

- **What the master sees.** Its prompt and `get_work_state` (`allowed_skills`) list the skills the work item's project may use: id, name, description, `read_only` and `risk`. Never a secret, a server command or a credential reference. The tool schema of `submit_plan_graph` is generated with those ids as an enum for each errand's optional `skills` list, so the master cannot name another.
- **The master's own skills.** The master session is read-only, so it is launched with the project's read-only skills and may use them to investigate. Write skills are for journeymen.
- **Validation.** A graph that lists a skill that does not exist, is not allowed for the project, or is listed twice in an errand is refused with every problem at once, like any other graph problem.
- **Journeymen.** An errand's journeyman is launched with exactly the skills its errand lists (`sessions.CreateRequest.skills`) and no others. An escalated journeyman, a retried one and a restarted one get the same list. A skill the library has dropped since the plan is skipped for the launch. Its prompt names them.
- **Inspectors.** An errand's inspector gets the read-only subset of the errand's skills, and the inspector of the whole change gets none. The read-only rule above still applies.
- **The API.** Every piece view (`GET /v1/work/{id}`, the graph, `skills`) carries `skills`, always an array.
- **Grade.** When an errand lists a skill, the facts in the skill's `risk` are set to yes by code with the reason `uses skill <name>` (like the sensitive-path facts), so the category scores, the floors and so the tier go up and a stronger journeyman is routed. The facts are checked against the grading rubric the request was created with: a fact that rubric lacks is ignored (and logged once), so editing the rubric never breaks a running request.
- **Approval.** A plan in which any errand uses a skill that is not read-only is a `risky` decision under the autonomy policy: when the policy asks (all nine levels do today), the owner must approve the plan before building starts, even at levels that hand the plan off alone. The approval request (`class` `risky`, `data.kind` `handoff`) reads "This plan gives journeymen access to: <skill names>" and carries `data.skills` as `[{id, name, read_only}]`. Read-only skills alone never trigger it (the request lists them in `data.skills` when it is asked anyway). After handoff a graph that adds a write skill is refused until the plan is revised and approved.

### Recommended risk facts

Set `risk` to the facts an errand with that access deserves, from the shipped grading rubric:

| Skill | Recommended `risk` |
| --- | --- |
| AWS or another cloud, with write access | `irreversible_or_publishes_outside` |
| Production database, with write access | `changes_stored_data_or_schema` |
| Payment or billing API | `changes_billing_budget_or_pricing`, `irreversible_or_publishes_outside` |
| Identity, secrets manager | `handles_secrets_or_credentials`, `touches_auth_or_permissions` |
| Read replica, logs, metrics (read-only) | none |

`GET /v1/work/routing` lists the fact ids of the rubric in force.
