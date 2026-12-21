// The rules ported from the Mac app's AgentKit, checked against the cases its Swift tests describe.
import { describe, expect, it } from "vitest";
import { fraction, jobEntry, layout, ringMark, sorted, stepper, taskEntry, taskStanding, workItem, type NavEntry } from "../logic/nav";
import { Answers, applyChat, blocks, emptyChat, loadChat, toolFields, toolHeadline } from "../logic/chat";
import { activityRow, decisions } from "../logic/work";
import { label } from "../keys";

describe("taskStanding", () => {
  it("is done only once closed, merged or not", () => {
    expect(taskStanding("finished", false, true, "MERGED")).toEqual({ state: "finished", label: "Merged" });
    expect(taskStanding("working", false, true, "")).toEqual({ state: "finished", label: "Closed" });
  });
  it("needs the owner when it waits, finished or stopped", () => {
    expect(taskStanding("waiting", false, false, "").state).toBe("needsYou");
    expect(taskStanding("finished", false, false, "")).toEqual({ state: "needsYou", label: "Ready for review" });
    expect(taskStanding("working", true, false, "")).toEqual({ state: "needsYou", label: "Stopped" });
    expect(taskStanding("working", false, false, "")).toEqual({ state: "working", label: "Working" });
  });
});

describe("work entries", () => {
  const w = (phase: string, extra: Record<string, unknown> = {}) => workItem({ id: "a", title: "T", repo: "r", phase, ...extra })!;
  it("rings and fractions follow the phase", () => {
    expect(ringMark("planning", false)).toMatchObject({ symbol: "brain", ring: { kind: "progress" } });
    expect(ringMark("merged", false)).toMatchObject({ symbol: "pull", dimmed: true });
    expect(ringMark("done", true).symbol).toBe("flag");
    expect(fraction("implementing", { done: 1, total: 4 })).toBe(0.25);
    expect(fraction("planning", null)).toBe(0.2);
    expect(fraction("cancelled", null)).toBeNull();
  });
  it("a delivered commission is a result to look at until opened", () => {
    const e = jobEntry(w("merged"), "Repo", new Set());
    expect(e).toMatchObject({ status: "Delivered", isFinished: true, unseenResult: true });
    expect(jobEntry(w("merged"), "Repo", new Set(["w:a"])).unseenResult).toBe(false);
  });
  it("what waits on the owner says so, and a closed commission waits on nobody", () => {
    expect(jobEntry(w("planning", { needs_you: 2 }), "", new Set())).toMatchObject({ status: "Waiting for you", state: "needsYou" });
    expect(jobEntry(w("planning", { needs_you: 2, closed: true }), "", new Set())).toMatchObject({ status: "Closed", needsYou: 0 });
  });
  it("the stepper marks done, current and upcoming", () => {
    const s = stepper("implementing");
    expect(s.steps.map((x) => x.state).slice(0, 5)).toEqual(["done", "done", "done", "current", "upcoming"]);
    expect(stepper("cancelled").steps.every((x) => x.state === "upcoming")).toBe(true);
  });
});

describe("layout", () => {
  const e = (id: string, repo: string, needs = 0, finished = false, updated = 0): NavEntry => ({
    id, title: id, subtitle: "", status: "", needsYou: needs, isFinished: finished, ring: null, sessionStatus: "",
    state: needs ? "needsYou" : finished ? "finished" : "working", repo, unseenResult: false, kind: "task", updated, costUSD: null,
  });
  it("puts Needs me first, then one group per project, then Earlier", () => {
    const groups = layout([e("a", "x"), e("b", "y", 1), e("c", "x")], [e("d", "x", 0, true)], "project", (r) => r.toUpperCase());
    expect(groups.map((g) => [g.title, g.entries.map((x) => x.id)])).toEqual([["Needs me", ["b"]], ["X", ["a", "c"]], ["Earlier", ["d"]]]);
  });
  it("sorts what needs the owner first, then the newest", () => {
    expect(sorted([e("old", "", 0, false, 1), e("new", "", 0, false, 5), e("me", "", 1, false, 0)], "attention").map((x) => x.id)).toEqual(["me", "new", "old"]);
  });
  it("a commission's agent never needs the owner itself", () => {
    const s = { id: "s", name: "Plan", repo: "r", model: "", tool: "claude", status: "waiting", exited: false, closed: false, work_id: "w" };
    expect(taskEntry(s, "").state).toBe("working");
  });
});

describe("chat", () => {
  const snap = { seq: 2, epoch: "e", messages: [{ id: "m1", role: "user", parts: [{ type: "text", text: "hi" }] }], status: "idle" };
  it("applies the next change and asks for a fresh snapshot on a gap or a new epoch", () => {
    const { state } = loadChat(emptyChat(), snap);
    const next = applyChat(state, { seq: 3, epoch: "e", type: "message", message: { id: "m2", role: "assistant", parts: [{ type: "text", text: "yo" }] } });
    expect(next.result).toBe("applied");
    expect(next.state.messages.map((m) => m.id)).toEqual(["m1", "m2"]);
    expect(applyChat(state, { seq: 5, epoch: "e", type: "status", status: "working" }).result).toBe("gap");
    expect(applyChat(state, { seq: 3, epoch: "other", type: "status" }).result).toBe("gap");
    expect(applyChat(state, { seq: 2, epoch: "e", type: "status" }).result).toBe("skipped");
  });
  it("holds changes that arrive before the snapshot", () => {
    const held = applyChat(emptyChat(), { seq: 3, epoch: "e", type: "status", status: "working" });
    expect(held.result).toBe("skipped");
    expect(loadChat(held.state, snap).state.working).toBe(true);
  });
  it("groups consecutive tool calls and skips reasoning", () => {
    const b = blocks([{ type: "tool", tool_id: "t1" }, { type: "thinking" }, { type: "tool", tool_id: "t2" }, { type: "text", text: "done" }]);
    expect(b.map((x) => x.kind)).toEqual(["group", "part"]);
  });
  it("answers join picked labels and typed text, keyed by question", () => {
    const q = { question: "Which?", multi_select: true, options: [{ label: "A" }, { label: "B" }] };
    const a = new Answers();
    a.pick(q, "A");
    a.pick(q, "B");
    a.write(q, "and C");
    expect(a.reply([q])).toEqual({ "Which?": "A, B, and C" });
    const single = { question: "One?", options: [{ label: "X" }] };
    a.pick(single, "X");
    a.write(single, "mine");
    expect(a.answer(single)).toBe("mine");
  });
  it("tool rows read a description first, then the summary", () => {
    expect(toolHeadline(JSON.stringify({ description: "Run  tests", command: "go test" }), "go test")).toEqual({ text: "Run tests", mono: false });
    expect(toolHeadline("{}", "go test")).toEqual({ text: "go test", mono: true });
    expect(toolFields(JSON.stringify({ zeta: 1, command: "ls" }))?.map((f) => f.label)).toEqual(["Command", "Zeta"]);
  });
});

describe("ledger", () => {
  it("lists open questions and approvals oldest first", () => {
    const open = [
      { id: 5, kind: "approval_request", at: "", from_role: "", to_role: "", title: "", body: "" },
      { id: 2, kind: "owner_question", at: "", from_role: "", to_role: "", title: "", body: "" },
      { id: 3, kind: "checkpoint", at: "", from_role: "", to_role: "", title: "", body: "" },
    ];
    expect(decisions(open).map((e) => e.id)).toEqual([2, 5]);
  });
  it("words the activity as the Mac app does", () => {
    expect(activityRow({ id: 1, kind: "directive", title: "Kickoff", from_role: "system", to_role: "manager", at: "", body: "" }).headline).toBe("Commission sent to the master");
    expect(activityRow({ id: 1, kind: "approval", data: { approved: true, version: 2 }, title: "", from_role: "", to_role: "", at: "", body: "" }).headline).toBe("You approved the plan (version 2)");
  });
});

describe("keys", () => {
  it("writes Mac bindings the Windows way", () => {
    expect(label("shift+cmd+e")).toBe("Ctrl+Shift+E");
    expect(label("ctrl+\\")).toBe("Ctrl+\\");
    expect(label("n")).toBe("N");
  });
});
