// The work page (JobsPage.swift): every commission and errand in one place, Needs me first, with the
// filters and grouping in view.
import { useEffect, useRef } from "react";
import { Button, NeedsYouDot, Ring, Segmented, StatusDot } from "../components/ui";
import { Icon } from "../components/Icon";
import {
  clearFilters, filtersActive, nav, openItem, present, repoTitle, setFilter, setState, showMore, toggleGroup, useStore,
} from "../store";
import { groupingTitle, Grouping, kindFilterTitle, KindFilter, NavEntry, NavGroup, needsAttention, needsMe, stateFilterTitle, StateFilter, statusLine } from "../logic/nav";
import { dollars, relativeTime } from "../logic/format";
import { StartButtons } from "./StartBar";

function Mark({ e, size }: { e: NavEntry; size: number }) {
  return e.ring ? <Ring mark={e.ring.mark} progress={e.ring.progress} size={size} /> : <span className="dot-box" style={{ width: size, height: size }}><StatusDot status={e.sessionStatus} size={Math.round(size * 0.32)} /></span>;
}

function Card({ e, selected }: { e: NavEntry; selected: boolean }) {
  return (
    <button className={"job-card" + (selected ? " selected" : "") + (e.isFinished && !e.unseenResult ? " finished" : "")} onClick={() => openItem(e.id)}
      aria-label={`${e.title}, ${statusLine(e)}${needsAttention(e) ? ", needs you" : ""}`}>
      <div className="job-card-top">
        <Mark e={e} size={34} />
        {needsAttention(e) && <NeedsYouDot />}
      </div>
      <div className="job-card-title">{e.title}</div>
      {e.subtitle && <div className="job-card-sub">{e.subtitle}</div>}
      <div className="job-card-foot">
        <span className={needsMe(e) ? "" : "muted"}>{statusLine(e)}</span>
        {e.costUSD != null && e.costUSD > 0 && <span className="muted mono">{dollars(e.costUSD)}</span>}
      </div>
    </button>
  );
}

function Row({ e, selected }: { e: NavEntry; selected: boolean }) {
  return (
    <button className={"job-row" + (selected ? " selected" : "") + (e.isFinished && !e.unseenResult ? " finished" : "")} onClick={() => openItem(e.id)}>
      <Mark e={e} size={26} />
      <b className="job-row-title">{e.title}</b>
      <span className="muted job-row-sub">{e.subtitle}</span>
      <span className={"job-row-status " + (needsMe(e) ? "" : "muted")}>{statusLine(e)}</span>
      <span className="muted job-row-time">{relativeTime(e.updated)}</span>
      <span className="muted mono job-row-cost">{e.costUSD ? dollars(e.costUSD) : ""}</span>
      <span className="job-row-dot">{needsAttention(e) && <NeedsYouDot />}</span>
    </button>
  );
}

function GroupTitle({ g, folded }: { g: NavGroup; folded: boolean }) {
  return (
    <span className="group-title">
      {g.kind === "repo" && <Icon name="chevron-right" size={11} className={"caret" + (folded ? "" : " open")} />}
      <span className={g.kind === "needsMe" ? "accent" : "muted"}>{g.title}</span>
      {g.kind === "needsMe" ? <span className="count-badge">{g.entries.length + g.hidden}</span> : <span className="faint">{g.entries.length + g.hidden}</span>}
    </span>
  );
}

export function WorkPage() {
  const s = useStore((s) => s);
  const n = nav(s);
  const search = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const h = () => search.current?.focus();
    window.addEventListener("guild:focus-search", h);
    return () => window.removeEventListener("guild:focus-search", h);
  }, []);
  const c = n.overall;
  const summary = [[c.needsYou, "need you"], [c.working, "working"], [c.finished, "done"]].filter(([k]) => (k as number) > 0).map(([k, w]) => `${k} ${w}`).join(" · ") || "Nothing yet";
  return (
    <div className="page-scroll">
      <div className="page work-page">
        <div className="page-head">
          <div>
            <h1>Work</h1>
            <div className="muted">{summary}</div>
          </div>
          <StartButtons />
        </div>
        <input ref={search} className="search page-search" placeholder="Search" value={s.query} aria-label="Search"
          onChange={(e) => setState({ query: e.target.value })}
          onKeyDown={(e) => { if (e.key === "Enter" && n.ids[0]) openItem(n.ids[0]); if (e.key === "Escape") setState({ query: "" }); }} />
        <div className="nav-controls">
          <Segmented ariaLabel="Show" value={s.stateFilter} onChange={(v) => setFilter("stateFilter", v)}
            options={(Object.keys(stateFilterTitle) as StateFilter[]).map((k) => ({ value: k, label: stateFilterTitle[k], count: n.stateCounts[k] }))} />
          <Segmented ariaLabel="Kind" value={s.kindFilter} onChange={(v) => setFilter("kindFilter", v)}
            options={(Object.keys(kindFilterTitle) as KindFilter[]).map((k) => ({ value: k, label: kindFilterTitle[k], count: n.kindCounts[k] }))} />
          <label className="inline-field">Project
            <select value={s.projectFilter} onChange={(e) => setFilter("projectFilter", e.target.value)}>
              <option value="">All projects</option>
              {n.projects.map((p) => <option key={p.repo} value={p.repo}>{repoTitle(p.repo, s)} ({p.count})</option>)}
              {s.projectFilter && !n.projects.some((p) => p.repo === s.projectFilter) && <option value={s.projectFilter}>{repoTitle(s.projectFilter, s)}</option>}
            </select>
          </label>
          <label className="inline-field">Group by
            <select value={s.grouping} onChange={(e) => setFilter("grouping", e.target.value as Grouping)}>
              {(Object.keys(groupingTitle) as Grouping[]).map((k) => <option key={k} value={k}>{groupingTitle[k]}</option>)}
            </select>
          </label>
          <span className="spacer" />
          <span className="segmented compact" role="radiogroup" aria-label="Layout">
            <button role="radio" aria-checked={s.pageLayout === "cards"} className={s.pageLayout === "cards" ? "on" : ""} title="Cards" onClick={() => setFilter("pageLayout", "cards")}><Icon name="grid" size={14} /></button>
            <button role="radio" aria-checked={s.pageLayout === "list"} className={s.pageLayout === "list" ? "on" : ""} title="List" onClick={() => setFilter("pageLayout", "list")}><Icon name="list" size={14} /></button>
          </span>
        </div>
        {!s.loaded ? (
          <div className="empty-state"><span className="spinner" /></div>
        ) : n.groups.every((g) => !g.entries.length) ? (
          n.total === 0 && s.repos.length === 0 ? (
            <div className="empty-state">
              <Icon name="folder" size={40} />
              <h3>Add your first project</h3>
              <p className="muted">Guild works in your git repositories. Add one, then start a commission or an errand in it.</p>
              <Button kind="primary" icon="plus" onClick={() => present({ kind: "settings", tab: "projects" })}>Add a project</Button>
            </div>
          ) : n.total === 0 ? (
            <div className="empty-state">
              <Icon name="clipboard" size={40} />
              <h3>Nothing here yet</h3>
              <p className="muted">Start a commission or an errand and it shows up here.</p>
              <Button kind="primary" onClick={() => present({ kind: "newCommission" })}>New commission</Button>
            </div>
          ) : (
            <div className="empty-state">
              <p className="muted">{filtersActive(s) ? "Nothing matches these filters." : "Nothing matches."}</p>
              {filtersActive(s) && <Button kind="link" onClick={clearFilters}>Clear filters</Button>}
            </div>
          )
        ) : (
          n.groups.map((g) => {
            const folded = g.kind === "repo" && s.collapsed.includes(g.id);
            return (
              <section key={g.id} className="group">
                {g.title && (g.kind === "repo" ? <button className="group-head" onClick={() => toggleGroup(g.id)} aria-expanded={!folded}><GroupTitle g={g} folded={folded} /></button> : <div className="group-head"><GroupTitle g={g} folded={false} /></div>)}
                {!folded && (s.pageLayout === "cards"
                  ? <div className="card-grid">{g.entries.map((e) => <Card key={e.id} e={e} selected={s.selectedID === e.id} />)}</div>
                  : <div className="row-list">{g.entries.map((e) => <Row key={e.id} e={e} selected={s.selectedID === e.id} />)}</div>)}
                {!folded && g.hidden > 0 && (
                  <div className="show-more">
                    <Button kind="link" small onClick={() => showMore(g)}>Show {Math.min(30, g.hidden)} more ({g.hidden} left)</Button>
                    {g.hidden > 30 && g.hidden <= 200 && <Button kind="link" small onClick={() => showMore(g, true)}>Show all</Button>}
                  </div>
                )}
              </section>
            );
          })
        )}
      </div>
    </div>
  );
}
