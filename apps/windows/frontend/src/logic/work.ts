// Ported from AgentKit/Work.swift and Business.swift (ActivityText): a commission's ledger in plain words.
import { ChatQuestion } from "./chat";
import { phaseLabel } from "./nav";

export interface WorkEntry {
  id: number; at: string; kind: string; from_role: string; to_role: string; title: string; class?: string; body: string;
  reply_to?: number; delivered_at?: string; resolved_at?: string; data?: any;
}

const d = (e: WorkEntry) => e.data ?? {};
export const isOpen = (e: WorkEntry) => !e.resolved_at;
export const needsOwner = (e: WorkEntry) => isOpen(e) && (e.kind === "owner_question" || e.kind === "approval_request");
export const decisions = (open: WorkEntry[]) => open.filter(needsOwner).sort((a, b) => a.id - b.id);
export const questions = (e: WorkEntry): ChatQuestion[] => d(e).questions ?? [];
export const context = (e: WorkEntry) => d(e).context || e.body;
export const version = (e: WorkEntry) => d(e).version ?? 0;
export const approvalKind = (e: WorkEntry) => d(e).kind ?? "";
export const isBudgetRequest = (e: WorkEntry) => e.kind === "approval_request" && approvalKind(e) === "budget";
export const isCostCapRequest = (e: WorkEntry) => isBudgetRequest(e) && !!d(e).cost_cap;
export const isCompletion = (e: WorkEntry) => e.kind === "checkpoint" && !!d(e).completion;
export const isLoopGuard = (e: WorkEntry) => e.kind === "owner_question" && d(e).kind === "loop_guard";
export const isSessionClosed = (e: WorkEntry) => e.kind === "owner_question" && d(e).kind === "session_closed";

export function notices(entries: WorkEntry[], after = 0, limit = 3) {
  return entries.filter((e) => (e.kind === "stalled" || e.kind === "violation") && e.id > after).sort((a, b) => b.id - a.id).slice(0, limit);
}

export function finalReport(entries: WorkEntry[], phase: string) {
  const finished = ["done", "pr_open", "draft_ready", "in_review", "merged", "not_merged"].includes(phase);
  if (!finished) return null;
  return [...entries].reverse().find(isCompletion) ?? null;
}

export interface ActivityRow { icon: string; headline: string; detail: string; quiet?: boolean }

const suffix = (t: string) => (t ? ": " + t : "");

export function activityRow(e: WorkEntry, entries: WorkEntry[] = []): ActivityRow {
  const x = d(e);
  const r = (icon: string, headline: string, detail = "", quiet = false): ActivityRow => ({ icon, headline, detail, quiet });
  switch (e.kind) {
    case "checkpoint": {
      if (isCompletion(e)) return r("flag", "Delivered" + suffix(e.title), e.body);
      if (x.checkpoint_kind === "cost_cap") return r("dollar", "Close to the budget" + suffix(e.title), e.body);
      const word = ({ finding: "Found", hypothesis: "Idea", risk: "Risk", alternative: "Alternative", shape: "Kind of commission", decision: "Master's note", direction: "Master's note" } as Record<string, string>)[x.checkpoint_kind] ?? "Update";
      return r("flag", word + suffix(e.title), e.body);
    }
    case "overlap": return r("copy", "Other work touches the same files" + suffix(x.overlap?.title ?? ""), "", true);
    case "decision": {
      const how = x.disposition === "ask" ? "The master needs your decision" : x.disposition === "inform" ? "The master decided and is telling you" : "The master decided";
      return r("branch", how + suffix(e.title), e.body);
    }
    case "owner_question":
      if (isSessionClosed(e)) return r("refresh", "Something stopped working", context(e));
      if (isLoopGuard(e)) return r("refresh", "Work paused: going in circles", context(e));
      return r("question", "Asked you" + suffix(questions(e)[0]?.question ?? e.title), context(e));
    case "owner_answer":
      if (x.you_decide) return r("person", "You left the decision to the master");
      return r("chevron-left", "You answered", e.body);
    case "plan_revised":
      return r("clipboard", x.state === "proposed" ? `A change to the plan is waiting for you (version ${version(e)})` : `Plan updated (version ${version(e)})`, e.body);
    case "approval_request":
      if (isBudgetRequest(e)) return r("dollar", isCostCapRequest(e) ? "The budget was reached" : "Waiting for you to approve going over budget", x.warning || e.body);
      return r("hand", `Asked you to approve ${approvalKind(e) === "plan_revision" ? "a change to the plan" : "the plan"} (version ${version(e)})`);
    case "approval":
      if (x.approved) return r("check-circle", x.auto ? `Plan approved automatically (version ${version(e)})` : `You approved the plan (version ${version(e)})`);
      return r("x-circle", `You sent the plan back (version ${version(e)})`, x.reason ?? "");
    case "phase":
      if (x.closed) return r("folder", "Commission closed", e.body);
      if (x.paused !== undefined) return r(x.paused ? "stop" : "chevron-right", x.paused ? "Paused" : "Resumed", e.body);
      return r("chevron-right", e.title ? "Now: " + phaseLabel(e.title.toLowerCase().replace(/ /g, "_")) : "Moved to the next stage", e.body);
    case "autonomy_changed":
      if (e.from_role === "system" && e.title) return r("gear", e.title);
      return r("gear", x.name ? `You chose to be involved: ${x.name}` : "Your involvement changed");
    case "directive":
      if (x.mirrored) return r("chevron-right", "You messaged the builder, and the master was told", e.body.replace(/^The owner told the worker:\s*/, ""));
      if (e.from_role === "owner") return r("chat", "You messaged the master", e.body);
      if (e.title === "Kickoff") return r("send", "Commission sent to the master");
      return r("chat", "Note to the master", e.body, true);
    case "planner_reply": return r("chat", "The master replied" + suffix(e.body || e.title));
    case "consult": {
      const reply = entries.slice().reverse().find((a) => a.kind === "consult_answer" && a.reply_to === e.id);
      return r("chat", "The builder asked the master" + suffix(x.question || e.body), reply ? "Master answered: " + reply.body : x.context ?? "");
    }
    case "consult_answer": return r("chevron-left", "The master answered the builder", e.body);
    case "worker_idle": return r("dots", "The builder is waiting for the master", "", true);
    case "stalled": return r("x-octagon", "Stuck" + suffix(e.title && e.title !== "Stalled" ? e.title : ""), e.body);
    case "violation": return r("x-octagon", "The master tried to change files and was stopped", e.body);
    case "progress":
      if (x.refreshed) return r("refresh", "The master looked at the builder's latest work");
      if (x.pr_ended) return r("pull", "The deliverable was merged or closed", e.body);
      if (x.done) return r("check-circle", "The builder says it is finished", [x.summary, x.verification].filter(Boolean).join("\n"));
      if (x.milestone) return r("flag", "Progress" + suffix(x.milestone), x.summary ?? "");
      if (e.title === "Worker started") return r("hammer", "Building started", x.plan_version ? `From plan version ${x.plan_version}` : "");
      if (e.title.endsWith(" restarted")) return r("refresh", (e.title.toLowerCase().startsWith("worker") ? "The builder" : "The master") + " was restarted", "", true);
      return r("dot", e.title || "Progress", e.body);
    default:
      return r("dot", e.title || "Update", e.body);
  }
}

export const AUTONOMY_SUMMARY: Record<number, string> = {
  1: "Gets on with it. You hear from it only when it is stuck or wants to change what you asked for.",
  2: "Works on its own and tells you when the plan is ready. It asks before changing what you asked for.",
  3: "Makes the usual calls itself and tells you about them. It asks before changing what you asked for.",
  4: "Makes small calls itself and tells you about them, but waits for your approval before building starts.",
  5: "Handles small decisions and tells you. It asks you about important assumptions and waits for your approval of the plan.",
  6: "Asks you about every assumption and waits for your approval of the plan. It still picks how to build things and tells you.",
  7: "Checks with you before each decision, from how to build it to what the plan says.",
  8: "Checks every decision with you and has you sign off the finish line before building starts.",
  9: "Checks everything with you: you confirm its assumptions, sign off the plan and the finish line, and hear from it at every milestone.",
};

export const PIECE_STATUS: Record<string, string> = {
  planned: "Planned", ready: "Ready", building: "Building", verifying: "Checking", reviewing: "In review", merged: "Merged",
  failed: "Failed", blocked: "Blocked", skipped: "Skipped",
};
