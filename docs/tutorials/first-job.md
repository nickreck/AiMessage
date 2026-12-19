# Your first job

In this tutorial you hand Guild a small change as a **job** and follow it from the request to a pull request. A planner plans it, builders build it, reviewers inspect it, and you approve. It takes about as long as the change itself, and you will see every stage of the guild at work.

You need a Mac with macOS 26 or later, a GitHub account, and a small git repository you know well. Pick a change you could describe in two sentences, such as "add a `--version` flag to the command line" or "make the date format on the settings page match the rest of the app".

The app is called Guild; its command is still `aimessage`.

## 1. Install and set up

```bash
brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
brew install --cask nickreck/aimessage/aimessage claude-code
aimessage setup
aimessage doctor
```

`aimessage setup` asks which agents to enable, offers to sign in, asks for the folder that holds your repositories and wires up memory. `aimessage doctor` prints one line per check. Jobs run on Claude, so make sure the `claude` line says it is signed in. See [Getting started](../getting-started.md#run-setup) for every option.

If your repository is not under the folder you gave setup, add it:

```bash
aimessage repo add ~/work/api api
```

In the Mac app the same list is **Settings > Projects**, where **Add a project** takes a folder or a web address.

## 2. Ask for the job

Open the app with `aimessage`. Choose **New**, then **New job…** (or press `shift+cmd+j`; every key is in the [keyboard cheat sheet](../keyboard.md)). The sheet asks:

- **What do you want?** Describe the outcome, not the steps. Say what done looks like: "the command prints the version and exits 0; a test covers it".
- **Which project.** Pick your repository.
- **How involved do you want to be?** Leave the slider on **Balanced**, the middle position. The summary under it shows what the planner decides alone, what it decides and tells you, and what it asks you first. [Choosing how involved to be](choosing-autonomy.md) explains the other positions.
- **Who plans it.** A Claude model and an effort. The default is fine.
- **Budget** (optional). Set one, say $5, so you can see how the budget works. The job pauses and asks you before it goes over.

Leave **Fast lane** off: that switch skips planning and starts a single quick task instead.

Start it. The job appears on the work page with a progress ring and the status **Planning**.

## 3. Let the planner study the repository

Click the job to open its request page. The planner is a read-only agent: it reads your code in a scratch copy and cannot change anything. What it does shows under **Activity** in plain sentences.

If it needs something only you know, a question appears under **Decisions** at the top of the page. Answer it, or press **You decide** to hand that one choice back to the planner. You can also write to it at any time under **Message the planner**: add a requirement or change your mind, and it replies there.

## 4. Read the plan and approve it

When the plan is ready, the status changes to **Waiting for your approval** and an approval card appears under **Decisions**. At Balanced the planner always waits for you here.

Before you approve, read:

- **The plan.** Open the **Plan** row to read the whole text: the objective, the approach and the acceptance criteria. Check the criteria say what you meant by done.
- **The tasks.** The plan is cut into pieces, shown as tasks, each with its own scope (the paths it may touch). A small change is often one piece.
- **The estimated cost.** The approval carries a low and a high estimate for building the plan, worked out by code from each piece's grade and the model it is routed to. [The factory](../factory.md#estimates) explains the numbers.

If something is wrong, press **Send back** and give a reason; the planner revises the plan and asks again. Otherwise approve it.

## 5. Watch the pieces get built and reviewed

After approval the status moves to **Building**. Guild creates an integration branch, and one builder per piece starts in its own branch and git worktree. Pieces that do not depend on each other are built at the same time.

The **Tasks** section shows each piece, who builds it, where it stands and what it cost. A piece goes through these states:

1. **Building**: the builder works inside the piece's scope, runs the tests and reports what it did.
2. **Being reviewed**: an independent, read-only reviewer checks the piece against its acceptance criteria and the review checklist. The verdict is computed from what it found.
3. **Accepted and merged**: the planner reads the review and either accepts the piece, which merges it into the integration branch, or sends the same builder back with the findings it agrees with.

You do not have to watch. If a builder asks the planner something it may not answer alone, or a piece gets stuck, it shows up as a decision for you, and the Dock icon counts it. Open **Agents** to see which model runs each role, and **Open session** to read an agent's chat.

The **Spend** card shows what the job has cost so far against its budget. At 80 percent of the budget you are told; at 100 percent the job pauses and asks whether to raise it.

## 6. Review the deliverable

When every piece is merged, the planner checks the integrated branch as a whole (with one more review when there were two or more pieces), then finishes. Guild pushes the integration branch and opens **one draft pull request**. Its body lists the objective, the pieces with their builders and costs, the acceptance checklist and the planner's report. The status becomes **Delivered** and the **Deliverable** card links to the pull request.

Now it is your turn as the master. Read the pull request the way you would read a colleague's: check out the branch, run it, and read the diff against the acceptance criteria. When you are happy, mark it ready and merge it on GitHub (or with `gh pr merge`).

## From the terminal

Everything above is also on the command line, if you prefer it:

```bash
aimessage work new "add a --version flag that prints the version" -r api --autonomy 5 --cap 5
aimessage work ls
aimessage work show WORK        # phase, what needs you, sessions, cost
aimessage work plan WORK        # the current plan
aimessage work approve WORK
aimessage work pieces WORK      # every piece: status, builder model, cost, branch
```

`WORK` is the job's id, an id prefix or its title. See [Command line](../command-line.md).

## What you learned

- A job is planned before anyone writes code, and you see the plan, its pieces and its cost before you approve.
- Each piece is built in isolation and inspected before it counts.
- You stay in charge throughout: questions, approvals and budget come to you, and you merge the result.

Next: [Choosing how involved to be](choosing-autonomy.md), or read [Structured work](../work.md) for the full reference.
