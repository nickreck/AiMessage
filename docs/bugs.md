# Bugs

A bug is a problem found after the work was delivered: in a commission, in an errand, or somewhere in a project when nobody knows where it came from. Guild keeps every bug with its full history, so the [quality report](analytics.md) can show how many bugs each kind of work lets through, how bad they are, what kind of problem they are, who they hit and where in the product they are.

## The 30-second version

1. Attach a bug: describe what went wrong, or pick a GitHub issue of the project.
2. An assistant (the cheap model) names it and rates it: how serious it is, what kind of bug it is, how far it reaches and where it is. It also suggests how to fix it.
3. Change anything it got wrong. What you set stays yours.
4. Start the fix as an errand or a commission. The bug is fixed when the fix's pull request is merged, or, for a deployment bug, once the fix has deployed.

## Filing a bug

There are three ways to attach a bug:

| Where | What happens |
| --- | --- |
| A commission's page, **Attach a bug** | The bug belongs to that commission. Describe it, or give the number of a GitHub issue of the project's repository. Guild reads the issue and never changes or closes it. |
| **Attach bug** in the start bar (or the palette) | Describe it and pick the project. The assistant looks through the project's recent commissions and errands and links the bug to the one it came from. When nothing clearly fits, the bug stays on its own and is just as usable. |
| The daemon API | `POST /v1/work/{id}/bugs` for a commission, `POST /v1/bugs` for a project. See [Daemon API](api.md). |

Bugs link to where they came from; work items link to each other: see [Linked work](links.md).

Guild records what the feature was when the bug was found: when its pull request was merged, how many lines it changed and what the commission cost. The quality report uses them for the rates per merged commission and per changed line.

## Triage

Right after filing, one call to the cheap model reads the bug against what the work was asked to do, and suggests:

- a **title** (a GitHub issue keeps its own, and so does a title you set);
- a **way to fix it**: an errand (one agent, a focused change) or a commission (planned, in several parts);
- a **severity**, a **category**, an **impact** and an **area**, described below;
- a one-sentence **reason**.

The bug shows "Sorting…" or "Rating…" until triage is done. When triage gives nothing usable (the model is missing, fails, or answers with a value that is not on the lists below), the bug is kept without a suggestion and its fields stay **Not set** until you pick them. A triage cut short by quitting is run again the next time the daemon starts. You can start a fix while triage is still running.

Every suggestion is kept, even when you change the value, so the quality report can show how often triage was right.

## What a bug records

### Severity: how bad it is

| Severity | Meaning |
| --- | --- |
| Low | Cosmetic or minor; nothing is blocked. |
| Medium | A feature partly works, or there is a way around it. |
| High | A main feature is broken with no easy way around it. |
| Critical | Data loss, a security hole, or an outage with no way around it. |

### Category: what kind of bug it is

Categories keep, for example, deployment bugs apart from the bugs people using the product run into.

| Category | Meaning |
| --- | --- |
| User-facing (`user_facing`) | What people using the product see or do is wrong. |
| Deployment (`deployment`) | The build, CI, a release, infrastructure, configuration, or the rollout of a running service. |
| Data (`data`) | Stored data is wrong, lost or corrupted. |
| Security (`security`) | A hole, a leak, or a limit that no longer holds. |
| Performance (`performance`) | Something is too slow or too heavy. |
| Developer (`developer`) | Tests, tooling, docs or the development setup. |

### Impact: how far it reaches

Impact is separate from severity: a critical bug can hit one person, and a low one can hit everyone.

| Impact | Meaning |
| --- | --- |
| One person (`one`) | One person or one workflow. |
| Some people (`some`) | Some people or some workflows. |
| Everyone (`everyone`) | Everyone using the product. |

### Area: where it is

The area is the part of the product the bug is in, in a few words, such as "Mac app: settings" or "cloud sync". It is free text of at most 60 characters. Spaces are tidied (trimmed and collapsed), so the same area typed twice counts as one in the quality report.

### Who set each value

Severity, category, impact and area each remember who set them: the assistant (`haiku`) or you (`owner`), and what the assistant suggested (`suggested_severity`, `suggested_category`, `suggested_impact`, `suggested_area`). A value you set is never replaced by triage, even when triage finishes after your change. A bug filed before categories existed shows its category, impact and area as **Not set**.

## Changing a bug

You can rename a bug, change its severity, category, impact or area, or close it as **Won't fix** or as a **Duplicate of** another bug, all in one change. Each change but the title is written to the bug's history with what it was and what it became (`severity_changed`, `category_changed`, `impact_changed`, `area_changed`). Nothing is changed when any part of the change is refused: an unknown severity, category or impact, an empty area or one longer than 60 characters, or a duplicate of a bug that is itself a duplicate.

The commission's page sets the severity. Through the API, `PATCH /v1/bugs/{id}` takes any of the fields:

```json
{"category": "deployment", "impact": "everyone", "area": "Release workflow"}
```

A closed bug (fixed, won't fix, duplicate) can be reopened when the problem is back; each reopen is counted. A bug waiting for a deploy can be reopened or closed as won't fix or a duplicate too.

In the Mac app, a bug card has the same controls: the **Kind of bug** and **Who it hits** menus, and a text field for the **Area**. The card says who set each value ("Set by you" or "Suggested by the assistant"), and the menus mark the value the assistant suggested with "(suggested)". Typing an area and pressing Return, or clicking **Save**, sends it to the daemon in the cleaned form above.

## Listing bugs

The **Bugs** list (from the palette) shows every bug, newest first. In the Mac app, the same list has a **Kind of bug** menu that shows one kind at a time, so deployment bugs can be read apart from user-facing ones. `GET /v1/bugs` narrows the list with `repo`, `status` (`open`, `fixing`, `awaiting_deploy`, `fixed`, `wont_fix`, `duplicate`) and `category`:

```text
GET /v1/bugs?category=deployment
GET /v1/bugs?category=user_facing&status=open
```

An unknown status or category is refused with the allowed values.

## Fixing a bug

Start the fix as an **errand** (one agent fixes it straight away) or as a **commission** (a new commission with its own plan and pieces). The suggested way is the main button. The fix is told the bug, its severity, category, impact and area, what the original work was asked to do, and its pull request and branch. For a GitHub issue, the fix's pull request ends with "Fixes #N", so GitHub closes the issue when it merges.

The bug is **Being fixed** while the fix runs and **Fixed** when the fix's pull request is merged. A fix that ends any other way (closed without merging, cancelled) returns the bug to **Open**, ready for another try.

## Deployment bugs wait for a deploy

A merged fix does not help a deployment bug until it is running. So when the fix of a bug whose category is **Deployment** merges, the bug is **Waiting for a deploy** (`awaiting_deploy`), not fixed. Every other category, and a bug with no category, is fixed when the fix merges, as above.

Each project can name the GitHub Actions workflow that deploys it, by its file name (`cloud-deploy.yml`) or its name (`Deploy to production`):

```text
guild repo deploy shop cloud-deploy.yml
guild repo deploy shop --clear
```

Or `PATCH /v1/repos/{name}/deploy` with `{"workflow": "cloud-deploy.yml"}`; an empty workflow clears it. The setting is `deploy_workflow` on the project in [Settings](settings.md).

While a bug waits, Guild reads that workflow's finished runs on the default branch every two minutes, and only then: with nothing waiting, it asks GitHub nothing.

Only runs that contain the fix's merge commit count: runs on that commit or a later one. Runs that started more than ten minutes before Guild saw the fix merge are not looked at.

- When any of those runs succeeded, the bug is **Fixed**, even if a later run failed: the fix is out. Its fixed time is when the newest successful run finished, so the quality report counts it fixed when it deployed, not when it merged.
- When none succeeded and the newest of them failed, was cancelled or timed out, the failure is written once to the bug's history (`deploy_failed`, with a link to the run) and counted, and the bug keeps waiting for a run that succeeds. A run started again on GitHub (a re-run) that fails again counts as another failure.
- Runs without the fix change nothing. When GitHub cannot be asked, Guild tries again two minutes later.

**Mark deployed** (`POST /v1/bugs/{id}/deployed`) fixes a waiting bug by hand. It is the only way when the project names no deploy workflow, or when GitHub did not give the fix's merge commit. Its history says you marked it.

Changing the category of a bug that already waits for a deploy does not end the wait: mark it deployed. Reopening a waiting bug clears its wait, and its next fix starts over.

In the Mac app, a bug waiting for its deploy shows the fix's pull request, a link to the last deploy run, how many deploys have failed, and **Mark deployed**. Each project's deploy workflow is set in **Settings > Projects**, with a **Deploy workflow** field that says what it does; it is the same setting as `guild repo deploy`.

The bug's history records each step: `merged_awaiting_deploy` (the pull request and its merge commit), `deploy_failed` and `deployed` (the run, or that you marked it). The bug also keeps `deploy_sha` (the merge commit), `deploy_waiting_at`, `deployed_at`, `deploy_run_url` (the page of the last run, or re-run, seen with the fix) and `deploy_failures`.
