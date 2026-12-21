# Your first commission

In this tutorial you hand Guild a small change as a **commission** and follow it from the request to a pull request. A master plans it, builders build it, reviewers check it, and you approve. It takes about as long as the change itself, and you will see every stage of the guild at work.

You need a Mac with macOS 26 or later, a GitHub account, and a small git repository you know well. Pick a change you could describe in two sentences, such as "add a `--version` flag to the command line" or "make the date format on the settings page match the rest of the app".

The app is called Guild; its command is `guild`.

## 1. Install and set up

```bash
brew tap nickreck/guild https://github.com/nickreck/Guild
brew install --cask nickreck/guild/guild claude-code
guild setup
guild doctor
```

`guild setup` asks which agents to enable, offers to sign in, asks for the folder that holds your repositories and wires up memory. `guild doctor` prints one line per check. Commissions run on Claude, so make sure the `claude` line says it is signed in. See [Getting started](../getting-started.md#run-setup) for every option.

If your repository is not under the folder you gave setup, add it:

```bash
guild repo add ~/work/api api
```

In the Mac app the same list is **Settings > Projects**, where **Add a project** takes a folder or a web address.

## 2. Ask for the commission

Open the app with `guild`. Choose **New**, then **New commission…** (or press `shift+cmd+j`; every key is in the [keyboard cheat sheet](../keyboard.md)). The start box asks:

- **What do you want built?** Describe the outcome, not the steps. Say what done looks like: "the command prints the version and exits 0; a test covers it".
- **Project.** Pick your repository from the project chip under the box.
- **How involved do you want to be?** Leave the slider on **Balanced**, the middle position. The summary under it shows what the master decides alone, what it decides and tells you, and what it asks you first. [Choosing how involved to be](choosing-autonomy.md) explains the other positions.
- **The master.** The model chip picks the Claude model that plans, and its **How much care** menu picks the effort. The default is fine.
- **Budget in dollars** (optional). Set one, say $5, so you can see how the budget works. The commission pauses and asks you before it goes over.

Leave the start box on **Commission**. Choosing **Errand** there skips planning and starts a single agent instead.

Start it. The commission appears on the work page with a progress ring and the status **Planning**.

## 3. Let the master study the repository

Click the commission to open its request page. The master is a read-only agent: it reads your code in a scratch copy and cannot change anything. What it does shows under **Activity** in plain sentences.

If it needs something only you know, a question appears under **Decisions** at the top of the page. Answer it, or press **You decide** to hand that one choice back to the master. You can also write to it at any time under **Message the master**: add a requirement or change your mind, and it replies there.

## 4. Read the plan and approve it

When the plan is ready, the status changes to **Waiting for your approval** and an approval card appears under **Decisions**. At Balanced the master always waits for you here.

Before you approve, read:

- **The plan.** Open the **Plan** row to read the whole text: the objective, the approach and the acceptance criteria. Check the criteria say what you meant by done.
- **The errands.** The plan is cut into pieces, shown as errands, each with its own scope (the paths it may touch). A small change is often one piece.
- **The estimated cost.** The approval carries a low and a high estimate for building the plan, worked out by code from each piece's grade and the model it is routed to. [The factory](../factory.md#estimates) explains the numbers.

If something is wrong, press **Send back** and give a reason; the master revises the plan and asks again. Otherwise approve it.

## 5. Watch the pieces get built and reviewed

After approval the status moves to **Building**. Guild creates an integration branch, and one builder per piece starts in its own branch and git worktree. Pieces that do not depend on each other are built at the same time.

The **Errands** section shows each piece, who builds it, where it stands and what it cost. A piece goes through these states:

1. **Building**: the builder works inside the piece's scope, runs the tests and reports what it did.
2. **Being reviewed**: an independent reviewer, who cannot change the code, runs the tests and checks the piece against its acceptance criteria and the review checklist. The verdict is computed from what it found.
3. **Accepted and merged**: the master reads the review and either accepts the piece, which merges it into the integration branch, or sends the same builder back with the findings it agrees with.

You do not have to watch. If a builder asks the master something it may not answer alone, or a piece gets stuck, it shows up as a decision for you, and the Dock icon counts it. Open **Agents** to see which model runs each role, and **Open session** to read an agent's chat.

The **Spend** card shows what the commission has cost so far against its budget. At 80 percent of the budget you are told; at 100 percent the commission pauses and asks whether to raise it.

## 6. Review the deliverable

When every piece is merged, the master checks the integrated branch as a whole (with one more review when there were two or more pieces), then finishes. Guild pushes the integration branch and opens **one draft pull request**. Its body lists the objective, the pieces with their builders and costs, the acceptance checklist and the master's report. The status becomes **Delivered** and the **Deliverable** card links to the pull request.

Now it is your turn as the master. Read the pull request the way you would read a colleague's: check out the branch, run it, and read the diff against the acceptance criteria. When you are happy, mark it ready and merge it on GitHub (or with `gh pr merge`).

## From the terminal

Everything above is also on the command line, if you prefer it:

```bash
guild work new "add a --version flag that prints the version" -r api --autonomy 5 --cap 5
guild work ls
guild work show WORK        # phase, what needs you, sessions, cost
guild work plan WORK        # the current plan
guild work approve WORK
guild work pieces WORK      # every piece: status, builder model, cost, branch
```

`WORK` is the commission's id, an id prefix or its title. See [Command line](../command-line.md).

## What you learned

- A commission is planned before anyone writes code, and you see the plan, its pieces and its cost before you approve.
- Each piece is built in isolation and reviewed before it counts.
- You stay in charge throughout: questions, approvals and budget come to you, and you merge the result.

Next: [Choosing how involved to be](choosing-autonomy.md), or read [Structured work](../work.md) for the full reference.
