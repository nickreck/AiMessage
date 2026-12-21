// The toolbar, the work bar of pills under it, and the hint bar along the bottom (Chrome.swift, Navigation.swift).
import { useState } from "react";
import { Icon } from "./Icon";
import { IconButton, Menu, NeedsYouDot, Popover, Ring, Segmented, StatusDot } from "./ui";
import {
  backToPage, currentID, isEngineer, nav, openItem, present, reload, repoTitle, setFilter, setState, useStore,
} from "../store";
import { keyLabel, tip } from "../keys";
import { kindWord, needsAttention, NavEntry, sortTitle, Sort, stateFilterTitle, StateFilter, statusLine, tabTitle } from "../logic/nav";
import { dollars, resetsText, tokens } from "../logic/format";
import { StartMenu } from "../pages/StartBar";

function BudgetCapsule() {
  const budget = useStore((s) => s.budget);
  const tools: any[] = budget?.tools ?? [];
  const tokenMode = budget?.mode === "tokens";
  if (!tools.length) return <span className="app-title">Guild</span>;
  const resets = resetsText(budget?.to ?? "");
  return (
    <div className="budget" title="Spend this month">
      {tools.map((t) => {
        const name = (t.tool ?? "").replace(/^./, (c: string) => c.toUpperCase());
        const windows: any[] = t.windows ?? [];
        return (
          <span key={t.tool} className="budget-line">
            <b>{name}</b>
            {windows.length === 0 && <span className="muted">{t.spend === "unavailable" ? "spend unavailable" : t.spend} · {tokens(t.total_tokens)} tokens</span>}
            {windows.map((w) => {
              const ratio = tokenMode ? w.token_ratio ?? (w.used_percent != null ? w.used_percent / 100 : null) : w.spend_ratio;
              const tone = ratio == null ? "good" : ratio >= 1 ? "bad" : ratio >= 0.8 ? "wait" : "good";
              const used = tokenMode ? tokens(w.total_tokens) : w.spend === "unavailable" ? "spend unavailable" : w.spend;
              const cap = tokenMode ? (w.token_budget != null ? tokens(w.token_budget) : null) : w.spend_budget != null ? dollars(w.spend_budget) : null;
              return (
                <span key={w.id} className="budget-window">
                  {windows.length > 1 && <span className="muted">{w.label}</span>}
                  {ratio != null && cap && <span className="bar"><span className={`bar-fill tone-${tone}`} style={{ width: `${Math.min(100, ratio * 100)}%` }} /></span>}
                  <span className={ratio != null && cap ? `tone-text-${tone}` : "muted"}>{cap ? `${used} of ${cap}` : `${used} · no limit`}</span>
                </span>
              );
            })}
          </span>
        );
      })}
      {resets && <span className="faint">{resets}</span>}
    </div>
  );
}

export function Toolbar() {
  const showingPage = useStore((s) => s.showingPage);
  const connected = useStore((s) => s.connected);
  const version = useStore((s) => s.version);
  const engineer = useStore((s) => isEngineer(s));
  return (
    <header className="toolbar">
      <div className="toolbar-left">
        <IconButton icon="grid" title={tip("Work", "back")} active={showingPage} onClick={backToPage} />
        {!showingPage && <StartMenu />}
      </div>
      <div className="toolbar-center">
        <BudgetCapsule />
        {!connected && <span className="pill tone-bad">Not connected</span>}
      </div>
      <div className="toolbar-right">
        <IconButton icon="gear" title={tip("Settings", "settings")} onClick={() => present({ kind: "settings" })} />
        <Menu icon="more" title="More" align="right" items={[
          { label: "Refresh", icon: "refresh", onClick: () => reload() },
          ...(engineer ? [{ label: "Keyboard shortcuts", icon: "keyboard", onClick: () => present({ kind: "help" }) }] : []),
          { separator: true, label: "" },
          { label: `Guild ${version}`, disabled: true },
        ]} />
      </div>
    </header>
  );
}

function Pill({ e, current }: { e: NavEntry; current: boolean }) {
  return (
    <button className={"work-pill" + (current ? " current" : "") + (e.isFinished ? " finished" : "")} onClick={() => openItem(e.id)}
      title={[e.title, kindWord(e.kind), statusLine(e)].join(" · ")}>
      {e.ring ? <Ring mark={e.ring.mark} progress={e.ring.progress} size={18} /> : <StatusDot status={e.sessionStatus} size={8} />}
      <span>{tabTitle(e.title)}</span>
      {needsAttention(e) && <NeedsYouDot />}
    </button>
  );
}

/** One pill per commission and errand, and a filter button (NavStyle.tabs). */
export function WorkBar() {
  const s = useStore((s) => s);
  const n = nav(s);
  const cur = currentID(s);
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const matches = n.matches.filter((e) => !q || e.title.toLowerCase().includes(q.toLowerCase()));
  return (
    <div className="work-bar">
      <div className="work-pills">{n.bar.map((e) => <Pill key={e.id} e={e} current={e.id === cur} />)}</div>
      <span className="menu-wrap">
        <button className="icon-btn popover-anchor-right" title="Filter and find" aria-label="Filter and find" onClick={() => setOpen((o) => !o)}>
          <Icon name="filter" size={16} />
        </button>
        <Popover open={open} onClose={() => setOpen(false)} align="right" width={380}>
          <div className="filter-panel">
            <input className="search" autoFocus placeholder="Find a commission or errand" value={q} onChange={(e) => setQ(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter" && matches[0]) { openItem(matches[0].id); setOpen(false); } }} />
            <Segmented ariaLabel="Show" value={s.stateFilter} onChange={(v) => setFilter("stateFilter", v)}
              options={(Object.keys(stateFilterTitle) as StateFilter[]).map((k) => ({ value: k, label: stateFilterTitle[k], count: n.stateCounts[k] }))} />
            <label className="inline-field">Sort
              <select value={s.barSort} onChange={(e) => setFilter("barSort", e.target.value as Sort)}>
                {(Object.keys(sortTitle) as Sort[]).map((k) => <option key={k} value={k}>{sortTitle[k]}</option>)}
              </select>
            </label>
            <div className="filter-list">
              {matches.map((e) => (
                <button key={e.id} className={"filter-row" + (e.id === cur ? " current" : "")} onClick={() => { openItem(e.id); setOpen(false); }}>
                  {e.ring ? <Ring mark={e.ring.mark} progress={e.ring.progress} size={24} /> : <StatusDot status={e.sessionStatus} />}
                  <span className="filter-row-text">
                    <b>{e.title}</b>
                    <span className="muted">{[kindWord(e.kind), e.subtitle, statusLine(e)].filter(Boolean).join(" · ")}</span>
                  </span>
                  {needsAttention(e) && <NeedsYouDot />}
                </button>
              ))}
              {!matches.length && <div className="muted empty-note">Nothing matches.</div>}
            </div>
          </div>
        </Popover>
      </span>
    </div>
  );
}

/** Key hints along the bottom, for an engineer only. */
export function HintBar() {
  const engineer = useStore((s) => isEngineer(s));
  const showingPage = useStore((s) => s.showingPage);
  if (!engineer) return null;
  const hints: [string, string][] = showingPage
    ? [["new", "new errand"], ["quick", "quick errand"], ["search", "find"], ["next", "next"], ["settings", "settings"], ["help", "help"]]
    : [["back", "work page"], ["prev", "previous"], ["next", "next"], ["view", "chat / terminal"], ["help", "help"]];
  return (
    <footer className="hint-bar">
      {hints.map(([a, words]) => keyLabel(a) && (
        <span key={a} className="hint"><kbd>{keyLabel(a)}</kbd>{words}</span>
      ))}
    </footer>
  );
}

export function Toasts() {
  const toast = useStore((s) => s.toast);
  const errors = useStore((s) => s.errors);
  return (
    <>
      {toast && <div className="toast" role="status" onClick={() => setState({ toast: "" })}>{toast}</div>}
      {errors.length > 0 && (
        <div className="alert-stack">
          {errors.map((e, i) => (
            <div key={i} className="alert" role="alert">
              <Icon name="x-circle" size={16} />
              <span>{e}</span>
              <button className="icon-btn" aria-label="Dismiss" onClick={() => setState((s) => ({ errors: s.errors.filter((_, j) => j !== i) }))}><Icon name="x" size={14} /></button>
            </div>
          ))}
        </div>
      )}
    </>
  );
}

export const projectName = repoTitle;
