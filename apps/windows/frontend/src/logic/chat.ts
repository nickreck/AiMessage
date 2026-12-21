// Ported from AgentKit/Chat.swift, ToolDetail.swift and ToolGroup.swift: a conversation as a snapshot plus
// numbered changes, and how its parts are drawn.

export interface ChatPart {
  type: "text" | "thinking" | "tool" | "image" | "file" | string;
  text?: string; tool?: string; tool_id?: string; summary?: string; input?: string; result?: string;
  done?: boolean; finished?: boolean; is_error?: boolean; name?: string; mime?: string; path?: string;
}
export interface ChatMessage { id: string; role: "user" | "assistant" | "system" | string; parts: ChatPart[]; at?: string; delivered?: boolean; streaming?: boolean; source?: string }
export interface ChatQuestion { question: string; header?: string; multi_select?: boolean; options?: { label: string; description?: string }[] }
export interface ChatPermission { id: string; tool: string; summary?: string; input?: string; questions?: ChatQuestion[] }
export interface ChatUsage { input?: number; output?: number; cache_read?: number; cache_create?: number }

export interface ChatState {
  loaded: boolean; messages: ChatMessage[]; working: boolean; permissions: ChatPermission[]; costUSD: number; usage: ChatUsage;
  context: number; contextWindow: number; permissionMode: string; model: string; exited: boolean; exitCode: number; seq: number;
  epoch: string; hasOlder: boolean; queued: any[];
}

export const emptyChat = (): ChatState => ({
  loaded: false, messages: [], working: false, permissions: [], costUSD: 0, usage: {}, context: 0, contextWindow: 0,
  permissionMode: "", model: "", exited: false, exitCode: 0, seq: 0, epoch: "", hasOlder: false, queued: [],
});

export const usageTotal = (u: ChatUsage) => (u.input ?? 0) + (u.output ?? 0) + (u.cache_read ?? 0) + (u.cache_create ?? 0);

export type Applied = "applied" | "skipped" | "gap";

export function loadChat(prev: ChatState, snap: any): { state: ChatState; result: Applied } {
  let state: ChatState = {
    ...emptyChat(),
    loaded: true,
    messages: snap.messages ?? [],
    hasOlder: !!snap.has_older,
    permissions: snap.permissions ?? [],
    working: snap.status === "working",
    costUSD: snap.cost_usd ?? 0,
    usage: snap.usage ?? {},
    context: snap.context ?? 0,
    contextWindow: snap.context_window ?? 0,
    permissionMode: snap.permission_mode ?? "",
    model: snap.model ?? "",
    exited: !!snap.exited,
    exitCode: snap.code ?? 0,
    seq: snap.seq ?? 0,
    epoch: snap.epoch ?? "",
  };
  let result: Applied = "applied";
  for (const e of prev.queued) {
    const r = applyChat(state, e);
    state = r.state;
    if (r.result === "gap") result = "gap";
  }
  return { state, result };
}

export function applyChat(s: ChatState, e: any): { state: ChatState; result: Applied } {
  if (!s.loaded) return { state: { ...s, queued: [...s.queued, e].slice(-2000) }, result: "skipped" };
  if (e.type === "reset") return { state: s, result: "gap" };
  if (e.epoch !== s.epoch) return { state: s, result: "gap" };
  const n = e.seq ?? 0;
  if (n <= s.seq) return { state: s, result: "skipped" };
  if (n !== s.seq + 1) return { state: s, result: "gap" };
  const next: ChatState = { ...s, seq: n };
  const totals = (t: any) => {
    if (!t) return;
    next.costUSD = t.cost_usd ?? next.costUSD;
    next.usage = t.usage ?? next.usage;
    next.context = t.context ?? next.context;
    next.contextWindow = t.context_window ?? next.contextWindow;
  };
  switch (e.type) {
    case "message": {
      const m: ChatMessage | undefined = e.message;
      if (m?.id) {
        const i = next.messages.findIndex((x) => x.id === m.id);
        next.messages = i >= 0 ? next.messages.map((x, j) => (j === i ? m : x)) : [...next.messages, m];
      }
      break;
    }
    case "status": next.working = e.status === "working"; totals(e.totals); break;
    case "totals": totals(e.totals); break;
    case "info":
      if (e.model) next.model = e.model;
      if (e.permission_mode) next.permissionMode = e.permission_mode;
      break;
    case "permission":
      if (e.permission?.id && !next.permissions.some((p) => p.id === e.permission.id)) next.permissions = [...next.permissions, e.permission];
      break;
    case "resolved": next.permissions = next.permissions.filter((p) => p.id !== e.id); break;
    case "exit": next.exited = true; next.exitCode = e.code ?? 0; next.working = false; next.permissions = []; break;
  }
  return { state: next, result: "applied" };
}

export function messageText(m: ChatMessage) {
  return m.parts.filter((p) => p.type === "text").map((p) => p.text ?? "").join("\n\n");
}

/** Consecutive tool calls in a message form one group; reasoning and empty text do not break a run. */
export type Block = { kind: "part"; index: number } | { kind: "group"; id: string; calls: ChatPart[] };

export function blocks(parts: ChatPart[]): Block[] {
  const out: Block[] = [];
  let calls: ChatPart[] = [];
  let start = 0;
  const flush = () => {
    if (!calls.length) return;
    out.push({ kind: "group", id: calls[0].tool_id || `#${start}`, calls });
    calls = [];
  };
  parts.forEach((p, i) => {
    if (p.type === "thinking" || (p.type === "text" && !p.text)) return;
    if (p.type === "tool") {
      if (!calls.length) start = i;
      calls.push(p);
      return;
    }
    flush();
    out.push({ kind: "part", index: i });
  });
  flush();
  return out;
}

const KNOWN: [string, string, boolean][] = [
  ["description", "Description", false], ["command", "Command", true], ["file_path", "File", true], ["path", "Path", true],
  ["notebook_path", "Notebook", true], ["pattern", "Pattern", true], ["glob", "Glob", true], ["query", "Query", false],
  ["url", "URL", true], ["prompt", "Prompt", false], ["subagent_type", "Agent", false], ["old_string", "Replace", true],
  ["new_string", "With", true], ["content", "Content", true], ["offset", "From line", false], ["limit", "Lines", false],
];

const asText = (v: unknown): string => (typeof v === "string" ? v : v == null ? "" : typeof v === "object" ? JSON.stringify(v, null, 2) : String(v));

export function toolFields(input: string | undefined): { label: string; value: string; mono: boolean }[] | null {
  if (!input) return null;
  let obj: any;
  try {
    obj = JSON.parse(input);
  } catch {
    return null;
  }
  if (!obj || typeof obj !== "object" || Array.isArray(obj) || !Object.keys(obj).length) return null;
  const out: { label: string; value: string; mono: boolean }[] = [];
  for (const [k, label, mono] of KNOWN) if (k in obj) out.push({ label, value: asText(obj[k]), mono });
  const used = new Set(KNOWN.map((k) => k[0]));
  for (const k of Object.keys(obj).sort()) {
    if (used.has(k)) continue;
    const v = asText(obj[k]);
    const words = k.replace(/_/g, " ");
    out.push({ label: words[0].toUpperCase() + words.slice(1), value: v, mono: v.includes("\n") || typeof obj[k] === "object" });
  }
  return out.filter((f) => f.value !== "");
}

export function toolHeadline(input: string | undefined, summary: string | undefined): { text: string; mono: boolean } {
  try {
    const d = JSON.parse(input ?? "")?.description;
    if (typeof d === "string" && d.trim()) return { text: d.trim().split(/\s+/).join(" "), mono: false };
  } catch {
    /* not JSON */
  }
  return { text: summary ?? "", mono: true };
}

export function toolResult(text: string): string {
  const t = text.trim();
  if (t.startsWith("{") || t.startsWith("[")) {
    try {
      return JSON.stringify(JSON.parse(t), null, 2);
    } catch {
      /* not JSON */
    }
  }
  return t;
}

/** The answers the daemon expects: the chosen labels joined by commas, plus anything typed, keyed by question text. */
export class Answers {
  picked: Record<string, string[]> = {};
  other: Record<string, string> = {};
  clone() {
    const a = new Answers();
    a.picked = { ...this.picked };
    a.other = { ...this.other };
    return a;
  }
  pick(q: ChatQuestion, label: string) {
    let now = [...(this.picked[q.question] ?? [])];
    if (q.multi_select) now = now.includes(label) ? now.filter((l) => l !== label) : [...now, label];
    else {
      now = now.length === 1 && now[0] === label ? [] : [label];
      delete this.other[q.question];
    }
    this.picked[q.question] = now;
  }
  write(q: ChatQuestion, text: string) {
    this.other[q.question] = text;
    if (!q.multi_select && text.trim()) this.picked[q.question] = [];
  }
  isPicked(q: ChatQuestion, label: string) {
    return (this.picked[q.question] ?? []).includes(label);
  }
  answer(q: ChatQuestion) {
    const parts = [...(this.picked[q.question] ?? [])];
    const typed = (this.other[q.question] ?? "").trim();
    if (typed) parts.push(typed);
    return parts.join(", ");
  }
  complete(qs: ChatQuestion[]) {
    return qs.length > 0 && qs.every((q) => this.answer(q) !== "");
  }
  reply(qs: ChatQuestion[]) {
    return Object.fromEntries(qs.map((q) => [q.question, this.answer(q)]));
  }
}

export const permissionModeLabel = (m: string) =>
  ({ default: "Ask first", acceptEdits: "Accept edits", plan: "Plan only", bypassPermissions: "Don't ask", dontAsk: "Read-only" } as Record<string, string>)[m] ?? m;

export function sourceLabel(source: string | undefined): string | null {
  switch (source) {
    case "manager": return "From master";
    case "worker": return "From builder";
    case "system": return "System";
    default: return null;
  }
}

export const stripSourceTag = (t: string) => t.replace(/^\[from [a-z]+\]\s*/i, "");
