// Ported from the Mac app's AgentKit (Navigation.swift, RequestList.swift, Work.swift, Logic.swift):
// where each commission and errand stands, how the work page groups them, and the words for it.
// Keep this in step with those files: both apps should list the same things the same way.

export type Tone = "good" | "wait" | "bad" | "quiet";

export const StatusGlyph = {
  words(status: string): string {
    switch (status) {
      case "working": return "Working";
      case "waiting": return "Waiting for you";
      case "approval": return "Needs approval";
      case "finished": return "Finished";
      case "stopped": return "Stopped";
      default: return status ? status[0].toUpperCase() + status.slice(1) : "";
    }
  },
  tone(status: string): Tone {
    switch (status) {
      case "working": case "finished": return "good";
      case "waiting": return "wait";
      case "approval": return "bad";
      default: return "quiet";
    }
  },
};

export type NavState = "needsYou" | "working" | "finished";
export type NavKind = "job" | "task";

/** Where a task stands. It is Done only once closed; until then a task that stopped waits for the owner to review it. */
export function taskStanding(status: string, exited: boolean, closed: boolean, prState: string): { state: NavState; label: string } {
  if (closed) return { state: "finished", label: (prState || "").toUpperCase() === "MERGED" ? "Merged" : "Closed" };
  switch (status) {
    case "waiting": case "approval": return { state: "needsYou", label: StatusGlyph.words(status) };
    case "finished": return { state: "needsYou", label: "Ready for review" };
    case "stopped": return { state: "needsYou", label: "Stopped" };
    default: return exited ? { state: "needsYou", label: "Stopped" } : { state: "working", label: StatusGlyph.words(status) };
  }
}

// MARK: Work phases

export const PHASES = ["planning", "awaiting_approval", "ready", "implementing", "verifying", "done", "pr_open", "draft_ready", "in_review", "merged", "not_merged", "cancelled"] as const;
export const STEPS = ["planning", "awaiting_approval", "ready", "implementing", "verifying", "pr_open", "draft_ready", "in_review", "merged"];

export function isLegacyDelivery(phase: string, closed: boolean) { return phase === "done" && closed; }

export function phaseLabel(phase: string, closed = false): string {
  switch (phase) {
    case "planning": return "Planning";
    case "awaiting_approval": return "Waiting for your approval";
    case "ready": return "Ready";
    case "implementing": return "Building";
    case "verifying": return "Reviewing";
    case "done": return closed ? "Delivered" : "Opening PR";
    case "pr_open": return "PR open";
    case "draft_ready": return "Draft ready";
    case "in_review": return "In review";
    case "merged": return "Merged";
    case "not_merged": return "Closed, not merged";
    case "cancelled": return "Cancelled";
    default: {
      const w = phase.replace(/_/g, " ");
      return w ? w[0].toUpperCase() + w.slice(1) : "";
    }
  }
}

export function isEnded(phase: string, closed: boolean) {
  return phase === "cancelled" || phase === "merged" || phase === "not_merged" || (phase === "done" && closed);
}

export interface Step { phase: string; label: string; state: "done" | "current" | "upcoming" }

export function stepper(phase: string, paused = false, closed = false) {
  const cancelled = phase === "cancelled", notMerged = phase === "not_merged";
  const stopped = cancelled || notMerged;
  const reached = isLegacyDelivery(phase, closed) ? STEPS.indexOf("verifying") + 1 : null;
  let index: number | null = null;
  if (!isLegacyDelivery(phase, closed) && (PHASES as readonly string[]).includes(phase)) {
    index = phase === "done" ? STEPS.indexOf("pr_open") : STEPS.indexOf(phase);
    if (index < 0) index = null;
  }
  if (index === null) index = reached;
  const steps: Step[] = STEPS.map((p, i) => {
    let state: Step["state"] = "upcoming";
    if (index !== null && !stopped) state = i < index ? "done" : i === index && reached === null ? "current" : "upcoming";
    return { phase: p, label: phaseLabel(p), state };
  });
  return { steps, cancelled, notMerged, paused: paused && !stopped, caption: phaseLabel(phase, closed) + (paused && !stopped ? " · paused" : "") };
}

// MARK: Work items

export interface WorkItem {
  id: string; title: string; repo: string; base: string; objective: string; shape: string; autonomy: number; phase: string;
  paused: boolean; managerSession: string; workerSession: string; planVersion: number; approvedVersion: number;
  createdAt: string; updatedAt: string; closed: boolean; needsYou: number; managerStatus: string; plannerModel: string;
  plannerEffort: string; pieces: { done: number; total: number } | null; chatUnread: number; typeLabel: string; costUSD: number | null;
}

export function workItem(j: any): WorkItem | null {
  if (!j?.id) return null;
  const total = j.pieces_total ?? 0;
  return {
    id: j.id, title: j.title || "Work", repo: j.repo ?? "", base: j.base ?? "", objective: j.objective ?? "", shape: j.shape ?? "",
    autonomy: j.autonomy ?? 0, phase: j.phase ?? "", paused: !!j.paused, managerSession: j.manager_session ?? "",
    workerSession: j.worker_session ?? "", planVersion: j.plan_version ?? 0, approvedVersion: j.approved_version ?? 0,
    createdAt: j.created_at ?? "", updatedAt: j.updated_at ?? "", closed: !!j.closed, needsYou: j.needs_you ?? 0,
    managerStatus: j.manager_status ?? "", plannerModel: j.planner_model || j.manager_model || "",
    plannerEffort: j.planner_effort || j.manager_effort || "", pieces: total > 0 ? { done: j.pieces_done ?? 0, total } : null,
    chatUnread: j.chat_unread ?? 0, typeLabel: j.type_label ?? "", costUSD: typeof j.cost_usd === "number" ? j.cost_usd : null,
  };
}

export const workReadOnly = (w: WorkItem) => w.closed || w.phase === "cancelled";
export const phaseWithPause = (w: WorkItem) => phaseLabel(w.phase, w.closed) + (w.paused && w.phase !== "cancelled" ? " · paused" : "");
export const piecesText = (p: { done: number; total: number }) => `${p.done} of ${p.total} pieces`;

// MARK: Rings

export type RingColor = "accent" | "wait" | "good" | "muted";
export type Ring = { kind: "progress" } | { kind: "full"; color: RingColor } | { kind: "dashed"; color: RingColor } | { kind: "empty" };
export interface RingMark { symbol: string; ring: Ring; dimmed: boolean }

export function ringMark(phase: string, closed: boolean): RingMark {
  const m = (symbol: string, ring: Ring, dimmed = false): RingMark => ({ symbol, ring, dimmed });
  if (isLegacyDelivery(phase, closed)) return m("flag", { kind: "full", color: "muted" }, true);
  switch (phase) {
    case "planning": return m("brain", { kind: "progress" });
    case "awaiting_approval": return m("brain", { kind: "full", color: "wait" });
    case "ready": return m("brain", { kind: "full", color: "accent" });
    case "implementing": return m("hammer", { kind: "progress" });
    case "verifying": return m("hammer", { kind: "dashed", color: "accent" });
    case "done": return m("pull", { kind: "dashed", color: "muted" });
    case "pr_open": return m("pull", { kind: "dashed", color: "accent" });
    case "draft_ready": return m("pull", { kind: "full", color: "accent" });
    case "in_review": return m("pull", { kind: "full", color: "good" });
    case "merged": return m("pull", { kind: "full", color: "muted" }, true);
    case "not_merged": return m("pull", { kind: "empty" }, true);
    case "cancelled": return m("x-octagon", { kind: "empty" }, true);
    default: return m("dots", { kind: "empty" });
  }
}

export function fraction(phase: string, pieces: { done: number; total: number } | null, closed = false): number | null {
  if (isLegacyDelivery(phase, closed)) return 1;
  if (["done", "pr_open", "draft_ready", "in_review", "merged"].includes(phase)) return 1;
  if (["not_merged", "cancelled"].includes(phase) || !(PHASES as readonly string[]).includes(phase)) return null;
  if (pieces && pieces.total > 0) return Math.min(1, Math.max(0, pieces.done / pieces.total));
  const i = STEPS.indexOf(phase);
  return i < 0 ? null : (i + 1) / 5;
}

// MARK: Entries

export interface NavEntry {
  id: string; title: string; subtitle: string; status: string; needsYou: number; isFinished: boolean;
  /** Set for a commission: its ring. */
  ring: { mark: RingMark; progress: number | null } | null;
  sessionStatus: string; state: NavState; repo: string; unseenResult: boolean; kind: NavKind; updated: number;
  costUSD: number | null;
}

export const needsAttention = (e: NavEntry) => e.needsYou > 0;
export const needsMe = (e: NavEntry) => needsAttention(e) || e.unseenResult;
export function statusLine(e: NavEntry) {
  if (!e.unseenResult || needsAttention(e)) return e.status;
  return (e.kind === "job" ? "Delivered" : "Finished") + " · take a look";
}
export const kindWord = (k: NavKind) => (k === "job" ? "Commission" : "Errand");

export const WORK_PREFIX = "w:";
export const workSelection = (id: string) => WORK_PREFIX + id;
export const selectionWorkID = (sel: string | null | undefined) => (sel && sel.startsWith(WORK_PREFIX) ? sel.slice(WORK_PREFIX.length) : null);

const time = (iso: string | undefined) => (iso ? Date.parse(iso) || 0 : 0);

export function jobEntry(w: WorkItem, projectTitle: string, seen: Set<string>): NavEntry {
  const delivered = isLegacyDelivery(w.phase, w.closed) || w.phase === "merged";
  const cancelled = !delivered && workReadOnly(w);
  const finished = delivered || cancelled;
  const needs = finished ? 0 : w.needsYou;
  const status = delivered ? "Delivered" : cancelled ? "Closed" : needs > 0 ? "Waiting for you" : [phaseWithPause(w), w.pieces ? piecesText(w.pieces) : ""].filter(Boolean).join(" · ");
  const id = workSelection(w.id);
  return {
    id, title: w.title, subtitle: projectTitle, status, needsYou: needs, isFinished: finished,
    ring: { mark: ringMark(w.phase, w.closed), progress: fraction(w.phase, w.pieces, w.closed) },
    sessionStatus: "", state: needs > 0 && !finished ? "needsYou" : finished ? "finished" : "working",
    repo: w.repo, unseenResult: delivered && !seen.has(id), kind: "job", updated: time(w.updatedAt), costUSD: w.costUSD,
  };
}

export interface Session {
  id: string; name: string; repo: string; model: string; tool: string; status: string; exited: boolean; closed: boolean;
  pr_state?: string; pr_number?: number; pr_url?: string; branch?: string; base_branch?: string; mode?: string; role?: string;
  work_id?: string; policy?: string; last_prompt_at?: string; started_at?: string; pinned?: boolean; effort?: string;
  git?: any; activity?: string; worktree?: string;
}

export const isWorkAgent = (s: Session) => !!s.work_id || s.role === "manager" || s.role === "worker" || s.role === "reviewer";
export const isChat = (s: Session) => s.mode === "chat";

export function taskEntry(s: Session, projectTitle: string): NavEntry {
  const standing = taskStanding(s.status, s.exited, s.closed, s.pr_state ?? "");
  const state: NavState = isWorkAgent(s) && standing.state === "needsYou" ? "working" : standing.state;
  return {
    id: s.id, title: s.name, subtitle: [projectTitle || s.repo, s.model].filter(Boolean).join(" · "), status: standing.label,
    needsYou: state === "needsYou" ? 1 : 0, isFinished: s.closed, ring: null, sessionStatus: s.status, state, repo: s.repo,
    unseenResult: false, kind: "task", updated: time(s.last_prompt_at) || time(s.started_at), costUSD: null,
  };
}

// MARK: Filters, grouping, sorting

export type StateFilter = "all" | "needsYou" | "working" | "finished";
export type KindFilter = "all" | "jobs" | "tasks";
export type Grouping = "project" | "status" | "none";
export type Sort = "attention" | "newest" | "oldest" | "name" | "project";

export const stateFilterTitle: Record<StateFilter, string> = { all: "All", needsYou: "Needs me", working: "Working", finished: "Done" };
export const kindFilterTitle: Record<KindFilter, string> = { all: "All", jobs: "Commissions", tasks: "Errands" };
export const groupingTitle: Record<Grouping, string> = { project: "Project", status: "Status", none: "None" };
export const sortTitle: Record<Sort, string> = { attention: "Needs me first", newest: "Newest", oldest: "Oldest", name: "Name", project: "Project" };

export function matchesState(f: StateFilter, e: NavEntry) {
  switch (f) {
    case "all": return true;
    case "needsYou": return needsMe(e);
    case "working": return e.state === "working";
    case "finished": return e.state === "finished";
  }
}
export const matchesKind = (f: KindFilter, e: NavEntry) => f === "all" || (f === "jobs" ? e.kind === "job" : e.kind === "task");

export interface NavGroup { id: string; title: string; kind: "needsMe" | "repo" | "all" | "earlier"; entries: NavEntry[]; hidden: number }

export function sorted(entries: NavEntry[], sort: Sort, repoTitle: (r: string) => string = (r) => r): NavEntry[] {
  const rank = (e: NavEntry) => (needsAttention(e) ? 0 : e.unseenResult ? 1 : 2);
  const cmpText = (a: NavEntry, b: NavEntry) => a.title.localeCompare(b.title, undefined, { sensitivity: "base" });
  return entries
    .map((e, i) => [e, i] as const)
    .sort(([a, ai], [b, bi]) => {
      let d = 0;
      switch (sort) {
        case "attention": d = rank(a) - rank(b) || b.updated - a.updated; break;
        case "newest": d = b.updated - a.updated; break;
        case "oldest": d = a.updated - b.updated; break;
        case "name": d = cmpText(a, b); break;
        case "project": {
          const x = a.repo ? repoTitle(a.repo) : "\uffff", y = b.repo ? repoTitle(b.repo) : "\uffff";
          d = x.localeCompare(y, undefined, { sensitivity: "base" }) || cmpText(a, b);
        }
      }
      return d || ai - bi;
    })
    .map(([e]) => e);
}

export function layout(active: NavEntry[], earlier: NavEntry[], grouping: Grouping, repoTitle: (r: string) => string): NavGroup[] {
  const all = [...active, ...earlier];
  const mine = [...all.filter(needsAttention), ...all.filter((e) => e.unseenResult && !needsAttention(e))];
  const taken = new Set(mine.map((e) => e.id));
  const groups: NavGroup[] = [];
  if (mine.length) groups.push({ id: "needs-me", title: "Needs me", kind: "needsMe", entries: mine, hidden: 0 });
  const rest = active.filter((e) => !taken.has(e.id));
  const later = earlier.filter((e) => !taken.has(e.id));
  if (grouping === "project") {
    const order: string[] = [];
    for (const e of rest) if (!order.includes(e.repo)) order.push(e.repo);
    for (const repo of order) groups.push({ id: "repo-" + repo, title: repo ? repoTitle(repo) : "Other", kind: "repo", entries: rest.filter((e) => e.repo === repo), hidden: 0 });
    if (later.length) groups.push({ id: "earlier", title: "Earlier", kind: "earlier", entries: later, hidden: 0 });
  } else if (grouping === "status") {
    const working = rest.filter((e) => e.state !== "finished");
    const done = [...rest.filter((e) => e.state === "finished"), ...later];
    if (working.length) groups.push({ id: "status-working", title: "Working", kind: "all", entries: working, hidden: 0 });
    if (done.length) groups.push({ id: "earlier", title: "Done", kind: "earlier", entries: done, hidden: 0 });
  } else {
    if (rest.length) groups.push({ id: "all", title: mine.length ? "Everything else" : "", kind: "all", entries: rest, hidden: 0 });
    if (later.length) groups.push({ id: "earlier", title: "Earlier", kind: "earlier", entries: later, hidden: 0 });
  }
  return groups;
}

export const PAGE_SIZE = 30;

export function page(groups: NavGroup[], extra: Record<string, number> = {}, limit = PAGE_SIZE): NavGroup[] {
  return groups.map((g) => {
    const shown = Math.max(0, limit + (extra[g.id] ?? 0));
    return g.entries.length > shown ? { ...g, entries: g.entries.slice(0, shown), hidden: g.entries.length - shown } : g;
  });
}

export function barEntries(entries: NavEntry[], sort: Sort, includeFinished: boolean, current: string | null, repoTitle: (r: string) => string) {
  return sorted(entries.filter((e) => includeFinished || e.state !== "finished" || needsMe(e) || e.id === current), sort, repoTitle);
}

export function counts(entries: NavEntry[]): Record<StateFilter, number> {
  return {
    all: entries.length,
    needsYou: entries.filter((e) => matchesState("needsYou", e)).length,
    working: entries.filter((e) => matchesState("working", e)).length,
    finished: entries.filter((e) => matchesState("finished", e)).length,
  };
}

export function tabTitle(title: string, limit = 22) {
  const t = title.trim();
  return t.length > limit && limit > 1 ? t.slice(0, limit - 1).trimEnd() + "…" : t;
}

export function searchMatches(e: NavEntry, query: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = [e.title, e.repo, e.subtitle].join(" ").toLowerCase();
  return words.every((w) => hay.includes(w));
}
