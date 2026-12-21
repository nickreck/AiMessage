// The app's model: what the daemon reports and what the window shows. One store, read with useStore().
import { useSyncExternalStore } from "react";
import { del, get, notify, post, subscribe, DaemonError, setWindowTitle } from "./api/client";
import {
  barEntries, counts, Grouping, jobEntry, KindFilter, layout, matchesKind, matchesState, NavEntry, NavGroup, page,
  searchMatches, selectionWorkID, Session, Sort, sorted, StateFilter, taskEntry, WorkItem, workItem, workSelection,
} from "./logic/nav";
import { applyChat, ChatState, emptyChat, loadChat } from "./logic/chat";

export type Sheet =
  | { kind: "newCommission"; prefill?: { title?: string; objective?: string; repo?: string } }
  | { kind: "newErrand" }
  | { kind: "settings"; tab?: string }
  | { kind: "help" }
  | { kind: "confirm"; title: string; message: string; action: string; destructive?: boolean; run: () => Promise<void> | void };

export type OpenTarget = { kind: "work"; id: string } | { kind: "session"; id: string };

export interface Repo { name: string; path: string; title?: string }
export interface Model { id: string; name: string; tool: string; default?: boolean }

export interface State {
  connected: boolean;
  loaded: boolean;
  loadError: string;
  version: string;
  platform: string;
  sessions: Session[];
  closedTasks: Session[];
  works: WorkItem[];
  repos: Repo[];
  activeRepo: string;
  models: Model[];
  settings: any;
  budget: any;
  showingPage: boolean;
  open: OpenTarget | null;
  selectedID: string | null;
  query: string;
  stateFilter: StateFilter;
  kindFilter: KindFilter;
  projectFilter: string;
  grouping: Grouping;
  pageLayout: "cards" | "list";
  barSort: Sort;
  collapsed: string[];
  groupLimits: Record<string, number>;
  seen: string[];
  sheet: Sheet | null;
  toast: string;
  errors: string[];
  chats: Record<string, ChatState>;
  /** Errands shown as their terminal rather than as a chat. */
  terminalView: Record<string, boolean>;
  /** Bumped when a commission changes, so its page refetches. */
  workRevision: Record<string, number>;
  windowFocused: boolean;
}

const stored = <T,>(key: string, fallback: T): T => {
  try {
    const v = localStorage.getItem(key);
    return v == null ? fallback : (JSON.parse(v) as T);
  } catch {
    return fallback;
  }
};
const keep = (key: string, v: unknown) => {
  try {
    localStorage.setItem(key, JSON.stringify(v));
  } catch {
    /* storage unavailable */
  }
};

let state: State = {
  connected: false, loaded: false, loadError: "", version: "", platform: "windows",
  sessions: [], closedTasks: [], works: [], repos: [], activeRepo: "", models: [], settings: {}, budget: {},
  showingPage: true, open: null, selectedID: null, query: "",
  stateFilter: stored("ui.stateFilter", "all"), kindFilter: stored("ui.kindFilter", "all"), projectFilter: stored("ui.projectFilter", ""),
  grouping: stored("ui.grouping", "project"), pageLayout: stored("ui.pageLayout", "cards"), barSort: stored("ui.barSort", "attention"),
  collapsed: stored("ui.collapsed", []), groupLimits: {}, seen: stored("ui.seen", []),
  sheet: null, toast: "", errors: [], chats: {}, terminalView: {}, workRevision: {}, windowFocused: document.hasFocus(),
};

const listeners = new Set<() => void>();
export function setState(patch: Partial<State> | ((s: State) => Partial<State>)) {
  const p = typeof patch === "function" ? patch(state) : patch;
  state = { ...state, ...p };
  cache = null;
  for (const l of listeners) l();
}
export const getState = () => state;
const subscribeStore = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
export function useStore<T>(pick: (s: State) => T): T {
  return useSyncExternalStore(subscribeStore, () => pick(state));
}

// MARK: Derived lists, worked out once per change

export interface NavSnapshot {
  groups: NavGroup[];
  ids: string[];
  bar: NavEntry[];
  matches: NavEntry[];
  stateCounts: Record<StateFilter, number>;
  kindCounts: Record<KindFilter, number>;
  projects: { repo: string; count: number }[];
  overall: Record<StateFilter, number>;
  total: number;
}

let cache: NavSnapshot | null = null;

export const repoTitle = (name: string, s: State = state) => s.repos.find((r) => r.name === name)?.title || name;
export const isEngineer = (s: State = state) => (s.settings?.audience || "engineer") !== "domain_expert";

export function nav(s: State = state): NavSnapshot {
  if (cache && s === state) return cache;
  const seen = new Set(s.seen);
  const title = (r: string) => repoTitle(r, s);
  const all: NavEntry[] = [];
  for (const w of s.works) all.push(jobEntry(w, w.repo ? title(w.repo) : "", seen));
  const taskList = [...s.sessions.filter((x) => !x.work_id && !isAgentRole(x)), ...s.closedTasks];
  for (const t of taskList) all.push(taskEntry(t, t.repo ? title(t.repo) : ""));
  const searched = all.filter((e) => searchMatches(e, s.query));
  const inProject = (e: NavEntry) => !s.projectFilter || e.repo === s.projectFilter;
  const shown = searched.filter((e) => inProject(e) && matchesState(s.stateFilter, e) && matchesKind(s.kindFilter, e));
  const ordered = sorted(shown, "attention", title);
  const groups = page(layout(ordered.filter((e) => e.state !== "finished"), ordered.filter((e) => e.state === "finished"), s.grouping, title), s.groupLimits);
  const current = currentID(s);
  const projects: { repo: string; count: number }[] = [];
  for (const e of searched.filter((e) => matchesState(s.stateFilter, e) && matchesKind(s.kindFilter, e))) {
    if (!e.repo) continue;
    const p = projects.find((x) => x.repo === e.repo);
    if (p) p.count++;
    else projects.push({ repo: e.repo, count: 1 });
  }
  const kindBase = searched.filter((e) => inProject(e) && matchesState(s.stateFilter, e));
  const snap: NavSnapshot = {
    groups,
    ids: groups.flatMap((g) => g.entries.map((e) => e.id)),
    bar: barEntries(shown, s.barSort, s.stateFilter === "finished", current, title),
    matches: sorted(shown, s.barSort, title),
    stateCounts: counts(searched.filter((e) => inProject(e) && matchesKind(s.kindFilter, e))),
    kindCounts: { all: kindBase.length, jobs: kindBase.filter((e) => e.kind === "job").length, tasks: kindBase.filter((e) => e.kind === "task").length },
    projects,
    overall: counts(all),
    total: all.length,
  };
  if (s === state) cache = snap;
  return snap;
}

const isAgentRole = (x: Session) => x.role === "manager" || x.role === "worker" || x.role === "reviewer";

/** The id of what is open: an agent of a commission counts as the commission. */
export function currentID(s: State = state): string | null {
  if (s.open?.kind === "work") return workSelection(s.open.id);
  if (s.open?.kind === "session") {
    const sess = s.sessions.find((x) => x.id === s.open!.id);
    if (sess?.work_id) return workSelection(sess.work_id);
    return s.open.id;
  }
  return s.selectedID;
}

export function entry(id: string): NavEntry | undefined {
  const s = state;
  const wid = selectionWorkID(id);
  if (wid) {
    const w = s.works.find((x) => x.id === wid);
    return w ? jobEntry(w, w.repo ? repoTitle(w.repo) : "", new Set(s.seen)) : undefined;
  }
  const t = s.sessions.find((x) => x.id === id) ?? s.closedTasks.find((x) => x.id === id);
  return t ? taskEntry(t, t.repo ? repoTitle(t.repo) : "") : undefined;
}

export const session = (id: string) => state.sessions.find((x) => x.id === id) ?? state.closedTasks.find((x) => x.id === id);
export const work = (id: string) => state.works.find((x) => x.id === id);

// MARK: Actions

export function showError(e: unknown) {
  const msg = e instanceof DaemonError || e instanceof Error ? e.message : String(e);
  setState((s) => ({ errors: [...s.errors.slice(-3), msg] }));
}

export function toast(msg: string) {
  setState({ toast: msg });
  setTimeout(() => {
    if (state.toast === msg) setState({ toast: "" });
  }, 4000);
}

export function setFilter<K extends "stateFilter" | "kindFilter" | "projectFilter" | "grouping" | "pageLayout" | "barSort">(key: K, value: State[K]) {
  keep("ui." + key, value);
  setState({ [key]: value } as Partial<State>);
}

export function clearFilters() {
  setFilter("stateFilter", "all");
  setFilter("kindFilter", "all");
  setFilter("projectFilter", "");
  setState({ query: "" });
}

export const filtersActive = (s: State = state) => s.stateFilter !== "all" || s.kindFilter !== "all" || !!s.projectFilter;

export function toggleGroup(id: string) {
  const collapsed = state.collapsed.includes(id) ? state.collapsed.filter((x) => x !== id) : [...state.collapsed, id];
  keep("ui.collapsed", collapsed);
  setState({ collapsed });
}

export function showMore(g: NavGroup, all = false) {
  setState((s) => ({ groupLimits: { ...s.groupLimits, [g.id]: (s.groupLimits[g.id] ?? 0) + (all ? g.hidden : Math.min(30, g.hidden)) } }));
}

export function markSeen(id: string) {
  if (state.seen.includes(id)) return;
  const seen = [...state.seen, id].slice(-2000);
  keep("ui.seen", seen);
  setState({ seen });
}

/** Opens a commission or an errand. */
export function openItem(id: string) {
  const wid = selectionWorkID(id);
  if (wid) {
    markSeen(id);
    setState({ open: { kind: "work", id: wid }, selectedID: id, showingPage: false });
  } else {
    setState({ open: { kind: "session", id }, selectedID: id, showingPage: false });
  }
  titleForOpen();
}

export function openSession(id: string) {
  setState({ open: { kind: "session", id }, showingPage: false });
  titleForOpen();
}

export function backToPage() {
  setState({ showingPage: true, open: null });
  titleForOpen();
}

/** Ctrl+] and Ctrl+[: the next or previous item on the bar. */
export function step(delta: number) {
  const ids = nav().bar.map((e) => e.id);
  if (!ids.length) return;
  const cur = currentID();
  const i = cur ? ids.indexOf(cur) : -1;
  const next = i < 0 ? (delta > 0 ? 0 : ids.length - 1) : Math.max(0, Math.min(ids.length - 1, i + delta));
  openItem(ids[next]);
}

export function jump(n: number) {
  const ids = nav().bar.map((e) => e.id);
  if (n >= 1 && n <= ids.length) openItem(ids[n - 1]);
}

function titleForOpen() {
  const cur = currentID();
  const e = !state.showingPage && cur ? entry(cur) : undefined;
  setWindowTitle(e ? `${e.title} - Guild` : "Guild");
}

export function present(sheet: Sheet) {
  setState({ sheet });
}
export function dismiss() {
  setState({ sheet: null });
}

// MARK: Loading

export async function reloadSessions() {
  try {
    const [open, closed] = await Promise.all([get("/v1/sessions"), get("/v1/sessions?closed=1&limit=300")]);
    setState({ sessions: open.sessions ?? [], closedTasks: closed.sessions ?? [] });
  } catch (e) {
    showError(e);
  }
}

export async function reloadWorks() {
  try {
    const r = await get("/v1/work?all=1");
    setState({ works: (r.work ?? []).map(workItem).filter(Boolean) as WorkItem[] });
  } catch (e) {
    showError(e);
  }
}

export async function reloadRepos() {
  try {
    const r = await get("/v1/repos");
    setState({ repos: r.repos ?? [], activeRepo: r.active ?? "" });
  } catch (e) {
    showError(e);
  }
}

export async function reloadSettings() {
  try {
    setState({ settings: await get("/v1/settings") });
  } catch (e) {
    showError(e);
  }
}

export async function reloadBudget() {
  try {
    setState({ budget: await get("/v1/budget") });
  } catch {
    /* budget is optional */
  }
}

export async function reloadModels() {
  try {
    setState({ models: (await get("/v1/models")).models ?? [] });
  } catch {
    /* models are optional */
  }
}

export async function setSetting(key: string, value: string) {
  try {
    const cfg = await post("/v1/settings", { key, value });
    setState({ settings: cfg });
    return true;
  } catch (e) {
    showError(e);
    return false;
  }
}

export async function reload() {
  try {
    const h = await get("/v1/health");
    setState({ version: h.version ?? "", connected: true, loadError: "" });
  } catch (e) {
    setState({ connected: false, loadError: e instanceof Error ? e.message : String(e), loaded: true });
    return;
  }
  await Promise.all([reloadSessions(), reloadWorks(), reloadRepos(), reloadSettings(), reloadBudget(), reloadModels()]);
  setState({ loaded: true });
}

// MARK: Chats

const chatLoads = new Map<string, Promise<void>>();

export function loadChatFor(id: string, force = false): Promise<void> {
  if (!force && chatLoads.has(id)) return chatLoads.get(id)!;
  const p = (async () => {
    try {
      const snap = await get(`/v1/sessions/${id}/chat?limit=150`);
      const prev = state.chats[id] ?? emptyChat();
      const { state: next, result } = loadChat(prev, snap);
      setState((s) => ({ chats: { ...s.chats, [id]: next } }));
      if (result === "gap") setTimeout(() => loadChatFor(id, true), 200);
    } catch (e) {
      showError(e);
    } finally {
      chatLoads.delete(id);
    }
  })();
  chatLoads.set(id, p);
  return p;
}

function onChatEvent(d: any) {
  const id = d.session;
  if (!id || !state.chats[id]) return; // only chats on screen (or opened before) are followed
  const { state: next, result } = applyChat(state.chats[id], d);
  if (result === "gap") {
    loadChatFor(id, true);
    return;
  }
  if (next !== state.chats[id]) setState((s) => ({ chats: { ...s.chats, [id]: next } }));
}

// MARK: Events

let started = false;

export function start() {
  if (started) return;
  started = true;
  reload();
  window.addEventListener("focus", () => setState({ windowFocused: true }));
  window.addEventListener("blur", () => setState({ windowFocused: false }));
  let worksTimer: number | undefined;
  subscribe((e) => {
    switch (e.type) {
      case "hello":
        if (!state.connected) reload();
        setState({ connected: true });
        break;
      case "_disconnected":
        setState({ connected: false });
        break;
      case "session": {
        const row = e.data as Session;
        if (!row?.id) break;
        setState((s) => {
          const inOpen = s.sessions.some((x) => x.id === row.id);
          if (row.closed) {
            return {
              sessions: s.sessions.filter((x) => x.id !== row.id),
              closedTasks: s.closedTasks.some((x) => x.id === row.id) ? s.closedTasks.map((x) => (x.id === row.id ? row : x)) : row.work_id ? s.closedTasks : [row, ...s.closedTasks],
            };
          }
          return {
            sessions: inOpen ? s.sessions.map((x) => (x.id === row.id ? { ...x, ...row } : x)) : [row, ...s.sessions],
            closedTasks: s.closedTasks.filter((x) => x.id !== row.id),
          };
        });
        break;
      }
      case "git": {
        const { id, git } = e.data ?? {};
        if (id) setState((s) => ({ sessions: s.sessions.map((x) => (x.id === id ? { ...x, git } : x)) }));
        break;
      }
      case "work": {
        const id = e.data?.id;
        if (id) setState((s) => ({ workRevision: { ...s.workRevision, [id]: (s.workRevision[id] ?? 0) + 1 } }));
        clearTimeout(worksTimer);
        worksTimer = window.setTimeout(reloadWorks, 250);
        break;
      }
      case "chat":
        onChatEvent(e.data ?? {});
        break;
      case "notify": {
        const d = e.data ?? {};
        const words = d.status === "approval" ? "needs approval" : d.status === "finished" ? "is ready for review" : "is waiting for you";
        const msg = `${d.name || "An errand"} ${words}`;
        if (!state.windowFocused && state.settings?.notify !== false) notify("Guild", msg);
        else if (!isOnScreen(d)) toast(msg);
        break;
      }
      case "toast":
        toast(e.data?.message ?? "");
        break;
    }
  });
  // Tell the daemon what is on screen, so it does not notify about it.
  setInterval(() => {
    const ids: string[] = [], workIDs: string[] = [];
    if (state.open?.kind === "session") ids.push(state.open.id);
    if (state.open?.kind === "work") workIDs.push(state.open.id);
    if (ids.length || workIDs.length) post("/v1/viewing", { ids, work_ids: workIDs }).catch(() => {});
  }, 2000);
  setInterval(reloadBudget, 60_000);
}

function isOnScreen(d: any) {
  if (state.showingPage || !state.open) return false;
  return d.kind === "work" ? state.open.kind === "work" && state.open.id === d.work_id : state.open.kind === "session" && state.open.id === d.id;
}

// MARK: Errands

export type CreateOutcome = { ok: true; id: string } | { ok: false; error: string; budget?: string };

export async function createSession(req: Record<string, unknown>, confirmBudget = false): Promise<CreateOutcome> {
  const body = { ...req, confirm_budget: confirmBudget };
  try {
    const pre = await post("/v1/sessions/preflight", body);
    if (pre.conflicts?.length) return { ok: false, error: pre.conflicts.join("\n") };
    if (pre.budget_warning && !confirmBudget) return { ok: false, error: pre.budget_warning, budget: pre.budget_warning };
    const row = await post("/v1/sessions", body);
    await reloadSessions();
    return { ok: true, id: row.id };
  } catch (e) {
    if (e instanceof DaemonError && e.status === 409 && e.payload.budget_warning) return { ok: false, error: e.payload.budget_warning, budget: e.payload.budget_warning };
    return { ok: false, error: e instanceof Error ? e.message : String(e) };
  }
}

export async function sessionAction(id: string, action: "kill" | "close" | "retry" | "remove" | "reopen") {
  try {
    if (action === "reopen") await post(`/v1/history/${id}/reopen`);
    else if (action === "remove") await del(`/v1/sessions/${id}`);
    else await post(`/v1/sessions/${id}/${action}`);
    await reloadSessions();
    if (action === "retry" || action === "reopen") loadChatFor(id, true);
  } catch (e) {
    showError(e);
  }
}

export async function setMode(id: string, mode: "chat" | "terminal") {
  try {
    await post(`/v1/sessions/${id}/mode`, { mode });
    await reloadSessions();
    if (mode === "chat") loadChatFor(id, true);
  } catch (e) {
    showError(e);
  }
}
