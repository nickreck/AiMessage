// A commission's page (WorkView.swift, WorkOverviewPage.swift): the header, a strip of pages (Overview, Master,
// one per piece) and the page chosen; the conversation with the master opens as a panel on the right.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { get, openURL, post } from "../api/client";
import { Button, Disclosure, ErrorLine, Markdown, Menu, Pill, Spinner, StatusDot } from "../components/ui";
import { Icon } from "../components/Icon";
import { isEngineer, openItem, openSession, present, reloadWorks, repoTitle, showError, useStore } from "../store";
import { InvolvementControl } from "../components/Involvement";
import { customDials, Dials, emptyPolicy, loadForm, parsePolicy, PolicySet, resolve, saveForm } from "../logic/dials";
import { phaseWithPause, stepper, fraction, workItem, WorkItem, workReadOnly, StatusGlyph } from "../logic/nav";
import { activityRow, AUTONOMY_SUMMARY, decisions, finalReport, notices, PIECE_STATUS, questions, version, WorkEntry, isBudgetRequest, isCostCapRequest, context } from "../logic/work";
import { ago, dollars, plural } from "../logic/format";
import { QuestionCard } from "./ErrandView";

interface Detail {
  work: WorkItem; raw: any; openItems: WorkEntry[]; needsYou: number; sessions: any[]; costText: string; capText: string;
  capPercent: number | null; capUSD: number | null; costLower: boolean; pieces: any[] | null; deliverables: any[]; plan: any; proposed: any;
  level: number; chatUnread: number; overlaps: any[];
}

function parseDetail(j: any): Detail | null {
  const w = workItem(j?.work);
  if (!w) return null;
  w.needsYou = j.needs_you ?? 0;
  const graph = j.graph;
  const pieces = graph?.pieces ?? null;
  if (pieces?.length) w.pieces = { done: pieces.filter((p: any) => p.status === "merged" || p.status === "skipped").length, total: pieces.length };
  const cost = j.cost ?? {};
  return {
    work: w, raw: j, openItems: j.open_items ?? [], needsYou: j.needs_you ?? 0, sessions: j.sessions ?? [],
    costText: cost.cost && cost.cost !== "unavailable" ? cost.cost : "unavailable", capText: cost.cap ?? "", capPercent: cost.percent ?? null,
    capUSD: cost.cap_micros != null ? cost.cap_micros / 1e6 : null, costLower: !!cost.lower_bound, pieces, deliverables: j.deliverables ?? [],
    plan: j.plan ?? null, proposed: j.proposed_plan ?? null, level: j.policy?.level ?? w.autonomy, chatUnread: j.chat_unread ?? 0, overlaps: j.overlaps ?? [],
  };
}

type Page = { kind: "overview" } | { kind: "master" } | { kind: "piece"; id: string };

export function CommissionView({ id }: { id: string }) {
  const revision = useStore((s) => s.workRevision[id] ?? 0);
  const [detail, setDetail] = useState<Detail | null>(null);
  const [entries, setEntries] = useState<WorkEntry[]>([]);
  const [error, setError] = useState("");
  const [page, setPage] = useState<Page>({ kind: "overview" });
  const [chatOpen, setChatOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(async () => {
    try {
      const [d, e] = await Promise.all([get(`/v1/work/${id}`), get(`/v1/work/${id}/entries?limit=500`)]);
      setDetail(parseDetail(d));
      setEntries(e.entries ?? []);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, [id]);
  useEffect(() => { setDetail(null); setPage({ kind: "overview" }); setChatOpen(false); }, [id]);
  useEffect(() => { refresh(); }, [refresh, revision]);

  /** Runs an action that answers with the commission's detail. */
  const act = async (path: string, body: unknown = {}) => {
    setBusy(true);
    try {
      const d = parseDetail(await post(`/v1/work/${id}/${path}`, body));
      if (d) setDetail(d);
      reloadWorks();
      refresh();
      return true;
    } catch (e) {
      showError(e);
      return false;
    } finally {
      setBusy(false);
    }
  };

  if (!detail) {
    return (
      <div className="page-scroll"><div className="page narrow">
        {error ? <div className="error-card"><b>Could not open this commission</b><ErrorLine text={error} /><Button onClick={refresh}>Try again</Button></div> : <div className="empty-state"><Spinner size={22} /></div>}
      </div></div>
    );
  }
  const w = detail.work;
  const readOnly = workReadOnly(w);
  const pages: Page[] = [{ kind: "overview" }, { kind: "master" }, ...(detail.pieces ?? []).map((p: any) => ({ kind: "piece", id: p.id }) as Page)];
  const pageTitle = (p: Page) => p.kind === "overview" ? "Overview" : p.kind === "master" ? "Master" : detail.pieces?.find((x: any) => x.id === p.id)?.title ?? p.id;
  const pageIcon = (p: Page) => p.kind === "overview" ? "grid" : p.kind === "master" ? "brain" : "hammer";
  const same = (a: Page, b: Page) => a.kind === b.kind && (a.kind !== "piece" || (b.kind === "piece" && a.id === b.id));
  const shown = pages.find((p) => same(p, page)) ?? pages[0];
  return (
    <div className="commission">
      <div className="page-scroll">
        <div className="page narrow">
          <div className="work-header">
            <span className="work-icon"><Icon name="clipboard" size={26} /></span>
            <div className="grow">
              <h1 className="work-title">{w.title}</h1>
              <div className="row wrap">
                <Pill text={phaseWithPause(w)} tone={readOnly ? "quiet" : w.paused ? "wait" : "good"} />
                {detail.needsYou > 0 && !readOnly && <Pill text={`${plural(detail.needsYou, "decision")} for you`} tone="bad" />}
                {w.pieces && <Pill text={`${w.pieces.done} of ${w.pieces.total} pieces`} />}
              </div>
              <div className="muted ellipsis">{[w.repo ? "Project: " + repoTitle(w.repo) : "", w.typeLabel && w.typeLabel !== "Not tagged yet" ? w.typeLabel : "", w.plannerModel ? "Master: " + w.plannerModel : ""].filter(Boolean).join(" · ")}</div>
            </div>
            <span className="badge-wrap">
              <Button icon="chat" onClick={() => setChatOpen(!chatOpen)}>Chat with the master</Button>
              {detail.chatUnread > 0 && <span className="badge">{detail.chatUnread > 99 ? "99+" : detail.chatUnread}</span>}
            </span>
            <Menu label="More" align="right" kind="secondary" items={[
              { label: w.paused ? "Resume commission" : "Pause commission", disabled: readOnly || busy, onClick: () => act(w.paused ? "resume" : "pause") },
              { label: "Restart master", disabled: readOnly, onClick: () => act("restart", { role: "manager" }) },
              ...(w.workerSession ? [{ label: "Restart builder", disabled: readOnly, onClick: () => act("restart", { role: "worker" }) }] : []),
              { label: "Open master session", disabled: !w.managerSession, onClick: () => openSession(w.managerSession) },
              { separator: true, label: "" },
              { label: "Cancel commission", danger: true, disabled: readOnly, onClick: () => present({ kind: "confirm", title: "Cancel this commission?", message: "Its agents stop and nothing more is built. What was built so far stays on its branches.", action: "Cancel commission", destructive: true, run: async () => { await act("cancel"); } }) },
              { label: "Close commission", disabled: w.closed, onClick: () => present({ kind: "confirm", title: "Close this commission?", message: "It moves to Earlier. Its sessions are closed.", action: "Close", run: async () => { await act("close"); } }) },
            ]} />
          </div>
          {readOnly && <div className="banner muted">This commission is {w.phase === "cancelled" ? "cancelled" : "closed"}. It is shown read-only.</div>}
          <div className="page-strip" role="tablist">
            {pages.map((p) => (
              <button key={p.kind + (p.kind === "piece" ? p.id : "")} role="tab" aria-selected={same(p, shown)} className={same(p, shown) ? "on" : ""} onClick={() => setPage(p)}>
                <Icon name={pageIcon(p)} size={14} /> {pageTitle(p)}
              </button>
            ))}
          </div>
          {shown.kind === "overview" && <Overview detail={detail} entries={entries} act={act} busy={busy} />}
          {shown.kind === "master" && <MasterPage detail={detail} entries={entries} id={id} />}
          {shown.kind === "piece" && <PiecePage piece={detail.pieces?.find((p: any) => p.id === shown.id)} entries={entries} />}
        </div>
      </div>
      {chatOpen && <MasterDrawer id={id} readOnly={readOnly} close={() => setChatOpen(false)} />}
    </div>
  );
}

function Section({ title, right, children }: { title: string; right?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="work-section">
      <div className="work-section-head"><h3>{title}</h3>{right}</div>
      <div className="work-section-body">{children}</div>
    </section>
  );
}

function Overview({ detail, entries, act, busy }: { detail: Detail; entries: WorkEntry[]; act: (p: string, b?: unknown) => Promise<boolean>; busy: boolean }) {
  const w = detail.work;
  const readOnly = workReadOnly(w);
  const [dismissed, setDismissed] = useState(0);
  const items = readOnly ? [] : decisions(detail.openItems);
  const frac = fraction(w.phase, w.pieces, w.closed);
  const st = stepper(w.phase, w.paused, w.closed);
  const report = finalReport(entries, w.phase);
  return (
    <div className="stack-lg">
      {notices(entries, dismissed).map((e) => (
        <div key={e.id} className={"notice " + (e.kind === "violation" ? "bad" : "wait")}>
          <Icon name="x-octagon" size={18} />
          <div className="grow">
            <b>{e.kind === "violation" ? "The master tried to change files and was stopped" : e.title || "Stalled"}</b>
            <div className="muted">{e.body}</div>
            <div className="row">
              {w.managerSession && <Button small onClick={() => openSession(w.managerSession)}>Open master chat</Button>}
              <Button small onClick={() => setDismissed(Math.max(dismissed, e.id))}>Dismiss</Button>
            </div>
          </div>
        </div>
      ))}
      {items.length > 0 && (
        <Section title="Decisions">
          <div className="stack">{items.map((e) => <DecisionCard key={e.id} e={e} detail={detail} act={act} busy={busy} />)}</div>
        </Section>
      )}
      {!readOnly && detail.overlaps.length > 0 && (
        <Section title="Overlapping work">
          <div className="stack">{detail.overlaps.map((o: any, i: number) => <div key={i}><b>{o.title || o.name || "Other work"}</b><div className="muted small">{(o.files ?? []).join(", ")}</div></div>)}</div>
        </Section>
      )}
      <Section title="What you asked for">
        {w.objective ? <Markdown text={w.objective} /> : <span className="muted">No description was recorded.</span>}
      </Section>
      <Section title="Progress" right={w.pieces && <span className="muted small">{w.pieces.done} of {w.pieces.total} pieces</span>}>
        {frac != null && <div className="progress"><span style={{ width: `${frac * 100}%` }} /></div>}
        <ol className={"stepper" + (st.cancelled || st.notMerged ? " stopped" : "")}>
          {st.steps.map((s) => <li key={s.phase} className={s.state}><span className="step-dot" />{s.label}</li>)}
        </ol>
        {(st.cancelled || st.notMerged || st.paused) && <div className="muted small">{st.caption}</div>}
      </Section>
      {detail.deliverables.length > 0 && (
        <Section title="Deliverable">
          {detail.deliverables.map((d: any, i: number) => (
            <div key={i} className="row">
              <Icon name="pull" size={16} />
              <span className="grow">{d.title || `Pull request #${d.number}`}</span>
              {d.state && <Pill text={d.state.toLowerCase()} />}
              {d.url && <Button small icon="external" onClick={() => openURL(d.url)}>Open</Button>}
            </div>
          ))}
        </Section>
      )}
      <Section title="Agents">
        {detail.sessions.length === 0 ? <span className="muted">No agent is working on this commission.</span> : (
          <div className="agent-list">
            {detail.sessions.map((s: any) => (
              <div key={s.id} className="agent-row">
                <StatusDot status={s.status} />
                <div className="grow">
                  <b>{s.role === "manager" ? "Master" : s.role === "worker" ? "Builder" : s.role === "reviewer" ? "Reviewer" : s.name}</b>
                  <span className="muted small"> · {s.model || "default model"} · {StatusGlyph.words(s.status)}</span>
                </div>
                <Button small onClick={() => openSession(s.id)}>Open session</Button>
              </div>
            ))}
          </div>
        )}
      </Section>
      <Spend detail={detail} act={act} />
      {report && (
        <Section title="Summary">
          <div className="tone-text-good"><Icon name="flag" size={14} /> Delivered.</div>
          <Markdown text={report.body || report.title} />
          <div className="muted small">The deliverable is left for you to review and merge.</div>
        </Section>
      )}
      <Involvement detail={detail} act={act} />
      {!readOnly && <MessageMaster act={act} />}
      <Section title="Activity">
        <Activity entries={entries} />
      </Section>
    </div>
  );
}

function DecisionCard({ e, detail, act, busy }: { e: WorkEntry; detail: Detail; act: (p: string, b?: unknown) => Promise<boolean>; busy: boolean }) {
  const [rejecting, setRejecting] = useState(false);
  const [reason, setReason] = useState("");
  const [raise, setRaise] = useState("");
  const [typed, setTyped] = useState("");
  if (e.kind === "owner_question") {
    const qs = questions(e);
    if (!qs.length) {
      return (
        <div className="question-card">
          <div className="row"><Icon name="question" size={18} className="sender" /><b className="grow">{e.title || "A question"}</b></div>
          <Markdown text={context(e)} />
          <textarea rows={2} placeholder="Your answer" value={typed} onChange={(x) => setTyped(x.target.value)} />
          <div className="row end">
            <Button onClick={() => act("answer", { entry: e.id, you_decide: true })}>You decide</Button>
            <Button kind="primary" disabled={!typed.trim() || busy} onClick={() => act("answer", { entry: e.id, text: typed.trim() })}>Send</Button>
          </div>
        </div>
      );
    }
    return <QuestionCard questions={qs} context={context(e)} submit={(a) => act("answer", { entry: e.id, answers: a })} decide={() => act("answer", { entry: e.id, you_decide: true })} />;
  }
  if (isBudgetRequest(e)) {
    return (
      <div className="decision-card">
        <div className="row"><Icon name="dollar" size={18} className="tone-text-wait" /><b className="grow">{isCostCapRequest(e) ? "The budget was reached" : "Go over budget?"}</b></div>
        <div className="muted">{e.data?.warning || e.body}</div>
        {isCostCapRequest(e) && (
          <label className="inline-field">Raise the budget to $<input className="short" value={raise} placeholder={detail.capUSD ? (detail.capUSD * 1.5).toFixed(0) : "50% more"} onChange={(x) => setRaise(x.target.value)} /></label>
        )}
        <div className="muted small">{isCostCapRequest(e) ? "Approving raises the budget and resumes the commission; empty raises it by half." : "Approving starts the building. Saying no pauses the commission."}</div>
        <div className="row end">
          <Button disabled={busy} onClick={() => act("reject", { version: version(e), reason: isCostCapRequest(e) ? "Budget not raised" : "Over budget" })}>No</Button>
          <Button kind="primary" disabled={busy} onClick={() => act("approve", { version: version(e), ...(raise && !isNaN(+raise) ? { raise_to: +raise } : {}) })}>Approve</Button>
        </div>
      </div>
    );
  }
  const plan = detail.proposed?.version === version(e) ? detail.proposed : detail.plan;
  return (
    <div className="decision-card">
      <div className="row"><Icon name="hand" size={18} className="tone-text-wait" /><b className="grow">Approve {e.data?.kind === "plan_revision" ? "this change to the plan" : "the plan"}{version(e) ? ` (version ${version(e)})` : ""}?</b></div>
      {e.body && <div className="muted">{e.body}</div>}
      {detail.raw.graph?.est_high_usd > 0 && (
        <div className="muted">Estimated cost: {dollars(detail.raw.graph.est_low_usd)} to {dollars(detail.raw.graph.est_high_usd)} for {plural(detail.raw.graph.pieces?.length ?? 0, "piece")}</div>
      )}
      {plan?.body && <Disclosure title="Read the plan"><Markdown text={plan.body} /></Disclosure>}
      {rejecting ? (
        <>
          <textarea rows={3} autoFocus placeholder="What should change? The master reads this." value={reason} onChange={(x) => setReason(x.target.value)} />
          <div className="row end">
            <Button onClick={() => { setRejecting(false); setReason(""); }}>Cancel</Button>
            <Button kind="primary" disabled={!reason.trim() || busy} onClick={() => act("reject", { version: version(e), reason: reason.trim() })}>Send it back</Button>
          </div>
        </>
      ) : (
        <div className="row end">
          <Button onClick={() => setRejecting(true)}>Send back…</Button>
          <Button kind="primary" disabled={busy} onClick={() => act("approve", { version: version(e) })}>Approve</Button>
        </div>
      )}
    </div>
  );
}

function Spend({ detail, act }: { detail: Detail; act: (p: string, b?: unknown) => Promise<boolean> }) {
  const [editing, setEditing] = useState(false);
  const [cap, setCap] = useState("");
  const cost = detail.costLower && detail.costText !== "unavailable" ? "at least " + detail.costText : detail.costText;
  return (
    <Section title="Spend" right={!workReadOnly(detail.work) && <Button kind="link" small onClick={() => { setCap(detail.capUSD ? String(detail.capUSD) : ""); setEditing(!editing); }}>Change budget</Button>}>
      <div className="spend-line">
        <b>{cost === "unavailable" ? "Not priced yet" : cost}</b>
        {detail.capText && <span className="muted">of {detail.capText}{detail.capPercent != null ? ` (${detail.capPercent}%)` : ""}</span>}
      </div>
      {detail.capPercent != null && <div className="progress"><span className={detail.capPercent >= 100 ? "bad" : detail.capPercent >= 80 ? "wait" : ""} style={{ width: `${Math.min(100, detail.capPercent)}%` }} /></div>}
      {editing && (
        <div className="row">
          <label className="inline-field">Budget $<input className="short" value={cap} autoFocus onChange={(e) => setCap(e.target.value)} placeholder="none" /></label>
          <Button small kind="primary" disabled={cap !== "" && (isNaN(+cap) || +cap < 0)} onClick={async () => { if (await act("cap", { usd: cap === "" ? 0 : +cap })) setEditing(false); }}>Save</Button>
          <span className="muted small">Empty uses the setting in Settings.</span>
        </div>
      )}
    </Section>
  );
}

function Involvement({ detail, act }: { detail: Detail; act: (p: string, b?: unknown) => Promise<boolean> }) {
  const [level, setLevel] = useState(detail.level);
  const [names, setNames] = useState<Record<number, string>>({});
  useEffect(() => setLevel(detail.level), [detail.level]);
  useEffect(() => { get("/v1/work/policy").then((p) => setNames(Object.fromEntries((p.presets ?? []).map((x: any) => [x.level, x.name])))).catch(() => {}); }, []);
  const readOnly = workReadOnly(detail.work);
  return (
    <Section title="How involved do you want to be?" right={<span className="muted small">{names[level] ?? ""}</span>}>
      <div className="slider-row">
        <span className="muted small">Free rein</span>
        <input type="range" min={1} max={9} step={1} value={level} disabled={readOnly} aria-label="How involved"
          onChange={(e) => setLevel(+e.target.value)} onMouseUp={() => level !== detail.level && act("autonomy", { level })} onKeyUp={() => level !== detail.level && act("autonomy", { level })} />
        <span className="muted small">Strict</span>
      </div>
      <div className="muted">{AUTONOMY_SUMMARY[level]}</div>
    </Section>
  );
}

function MessageMaster({ act }: { act: (p: string, b?: unknown) => Promise<boolean> }) {
  const [text, setText] = useState("");
  return (
    <Section title="Message the master">
      <div className="composer inline">
        <textarea rows={2} value={text} placeholder="Tell the master something. It reads it at its next step." onChange={(e) => setText(e.target.value)}
          onKeyDown={async (e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (text.trim() && (await act("message", { text: text.trim() }))) setText(""); } }} />
        <button className="send-btn" aria-label="Send" disabled={!text.trim()} onClick={async () => { if (await act("message", { text: text.trim() })) setText(""); }}><Icon name="send" size={15} /></button>
      </div>
    </Section>
  );
}

function Activity({ entries }: { entries: WorkEntry[] }) {
  const [all, setAll] = useState(false);
  const rows = useMemo(() => [...entries].reverse().map((e) => ({ e, r: activityRow(e, entries) })).filter((x) => all || !x.r.quiet), [entries, all]);
  const [limit, setLimit] = useState(40);
  if (!rows.length) return <span className="muted">Nothing has happened yet.</span>;
  return (
    <div className="activity">
      <label className="check small"><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> Show minor updates</label>
      {rows.slice(0, limit).map(({ e, r }) => (
        <div key={e.id} className={"activity-row" + (r.quiet ? " quiet" : "")}>
          <Icon name={r.icon} size={14} className="muted" />
          <div className="grow">
            <div>{r.headline}</div>
            {r.detail && <Disclosure title={<span className="muted small">Details</span>}><Markdown text={r.detail} /></Disclosure>}
          </div>
          <span className="faint small nowrap" title={new Date(e.at).toLocaleString()}>{ago(e.at)}</span>
        </div>
      ))}
      {rows.length > limit && <Button kind="link" small onClick={() => setLimit(limit + 40)}>Show more</Button>}
    </div>
  );
}

function MasterPage({ detail, entries, id }: { detail: Detail; entries: WorkEntry[]; id: string }) {
  const [plans, setPlans] = useState<any[]>([]);
  useEffect(() => { get(`/v1/work/${id}/plans`).then((p) => setPlans((p.plans ?? []).sort((a: any, b: any) => b.version - a.version))).catch(() => {}); }, [id, detail.work.planVersion]);
  const current = detail.plan;
  const mine = entries.filter((e) => e.from_role === "manager" || e.to_role === "manager").reverse();
  return (
    <div className="stack-lg">
      <Section title="Plan" right={current && <span className="muted small">Version {current.version} · {ago(current.created_at)}</span>}>
        {detail.proposed && <div className="banner wait">Version {detail.proposed.version} is waiting for your approval on the Overview.</div>}
        {current?.body ? <Markdown text={current.body} /> : <span className="muted">{detail.work.phase === "planning" ? "The master is still working on the plan." : "There is no plan yet."}</span>}
        {plans.length > 1 && (
          <Disclosure title={<span className="muted small">Earlier versions ({plans.length - 1})</span>}>
            {plans.filter((p) => p.version !== current?.version).map((p) => (
              <Disclosure key={p.version} title={`Version ${p.version} · ${p.state}${p.change_note ? " · " + p.change_note : ""}`}><Markdown text={p.body} /></Disclosure>
            ))}
          </Disclosure>
        )}
      </Section>
      <Section title="What the master sent and received">
        <Activity entries={mine.reverse()} />
      </Section>
      {detail.work.managerSession && <div><Button icon="chat" onClick={() => openSession(detail.work.managerSession)}>Open the master's session</Button></div>}
    </div>
  );
}

function PiecePage({ piece, entries }: { piece: any; entries: WorkEntry[] }) {
  if (!piece) return <span className="muted">This piece is no longer in the plan.</span>;
  const mine = entries.filter((e) => e.data?.piece === piece.id);
  return (
    <div className="stack-lg">
      <Section title={piece.title || piece.id} right={<Pill text={PIECE_STATUS[piece.status] ?? piece.status} tone={piece.status === "merged" ? "good" : piece.status === "failed" || piece.status === "blocked" ? "bad" : "quiet"} />}>
        <dl className="facts">
          {piece.model && <><dt>Builder</dt><dd>{piece.model}{piece.effort ? ` · ${piece.effort} effort` : ""}</dd></>}
          {piece.cost_usd > 0 && <><dt>Spent</dt><dd>{dollars(piece.cost_usd)}</dd></>}
          {(piece.est_low_usd || piece.est_high_usd) && <><dt>Estimate</dt><dd>{dollars(piece.est_low_usd)} to {dollars(piece.est_high_usd)}</dd></>}
          {piece.branch && <><dt>Branch</dt><dd className="mono">{piece.branch}</dd></>}
          {piece.attempts > 0 && <><dt>Attempts</dt><dd>{piece.attempts}</dd></>}
          {piece.blocked_reason && <><dt>Blocked</dt><dd>{piece.blocked_reason}</dd></>}
          {piece.fail_reason && <><dt>Failed</dt><dd>{piece.fail_reason}</dd></>}
        </dl>
        {piece.acceptance?.length > 0 && (<><h4>Done when</h4><ul>{piece.acceptance.map((a: string, i: number) => <li key={i}>{a}</li>)}</ul></>)}
        {piece.scope?.length > 0 && (<><h4>May change</h4><div className="mono small">{piece.scope.join(", ")}</div></>)}
        {piece.review?.summary && (<><h4>Review{piece.review.verdict ? ` · ${piece.review.verdict}` : ""}</h4><Markdown text={piece.review.summary} /></>)}
        <div className="row">
          {piece.session && <Button icon="chat" onClick={() => openSession(piece.session)}>Open builder session</Button>}
          {piece.reviewer_session && <Button onClick={() => openSession(piece.reviewer_session)}>Open reviewer session</Button>}
        </div>
      </Section>
      <Section title="Activity"><Activity entries={mine} /></Section>
    </div>
  );
}

function MasterDrawer({ id, readOnly, close }: { id: string; readOnly: boolean; close: () => void }) {
  const revision = useStore((s) => s.workRevision[id] ?? 0);
  const [items, setItems] = useState<any[]>([]);
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const load = useCallback(async () => {
    try {
      const c = await get(`/v1/work/${id}/chat`);
      const msgs = (c.messages ?? []).sort((a: any, b: any) => a.id - b.id);
      setItems(msgs);
      const newest = msgs[msgs.length - 1]?.id;
      if (newest && c.unread > 0) post(`/v1/work/${id}/chat/read`, { up_to: newest }).then(() => reloadWorks()).catch(() => {});
    } catch (e) {
      showError(e);
    }
  }, [id]);
  useEffect(() => { load(); }, [load, revision]);
  useEffect(() => { list.current?.scrollTo(0, list.current.scrollHeight); }, [items]);
  useEffect(() => {
    const k = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [close]);
  const send = async () => {
    const t = text.trim();
    if (!t) return;
    setSending(true);
    try {
      await post(`/v1/work/${id}/message`, { text: t });
      setText("");
      load();
    } catch (e) {
      showError(e);
    } finally {
      setSending(false);
    }
  };
  return (
    <>
      <div className="drawer-scrim" onClick={close} />
      <aside className="drawer" aria-label="Chat with the master">
        <div className="drawer-head"><b>Chat with the master</b><button className="icon-btn" aria-label="Close" onClick={close}><Icon name="x" size={16} /></button></div>
        <div className="drawer-body" ref={list}>
          {items.length === 0 && <div className="muted empty-note">No messages yet. Ask the master anything about the plan or the work.</div>}
          {items.map((m) => {
            const mine = m.from === "you";
            const bubble = ["message", "reply", "answer"].includes(m.kind);
            if (!bubble) return <div key={m.id} className="system-line muted">{m.title || m.text}</div>;
            return <div key={m.id} className={"msg " + (mine ? "mine" : "theirs")}><div className={"bubble " + (mine ? "bubble-mine" : "bubble-theirs")}>{mine ? <span className="pre-wrap">{m.text}</span> : <Markdown text={m.text} />}</div></div>;
          })}
        </div>
        {!readOnly && (
          <div className="composer">
            <textarea rows={1} value={text} placeholder="Message the master" onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); send(); } }} />
            <button className="send-btn" aria-label="Send" disabled={!text.trim() || sending} onClick={send}><Icon name="send" size={15} /></button>
          </div>
        )}
      </aside>
    </>
  );
}

/** New commission (Composer.swift, RequestOptionsCard.swift): what to do and the project, then one card with how
 *  involved (the six dials, or a preset for a domain expert), the master and the budget. */
export function NewCommissionSheet({ onClose, prefill }: { onClose: () => void; prefill?: { title?: string; objective?: string; repo?: string } }) {
  const repos = useStore((s) => s.repos);
  const models = useStore((s) => s.models);
  const settings = useStore((s) => s.settings);
  const active = useStore((s) => s.activeRepo);
  const engineer = useStore((s) => isEngineer(s));
  // Settings first, then what was chosen last time (JobFormMemory). A to-do's text and project win.
  const [saved] = useState(() => loadForm(localStorage));
  const [objective, setObjective] = useState(prefill?.objective ?? "");
  const title = prefill?.title ?? "";
  const [repo, setRepo] = useState(prefill?.repo || localStorage.getItem("commission.repo") || active || repos[0]?.name || "");
  const [planner, setPlanner] = useState("");
  const [effort, setEffort] = useState<string>(saved.effort ?? (settings?.work_planner_effort || settings?.work_manager_effort || ""));
  const [policy, setPolicy] = useState<PolicySet>(emptyPolicy);
  const [level, setLevel] = useState<number>(saved.level ?? settings?.work_autonomy ?? 0);
  const [dials, setDials] = useState<Dials | null>(saved.dials);
  const [budget, setBudget] = useState(saved.budget ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [warn, setWarn] = useState("");
  useEffect(() => {
    get("/v1/work/policy").then((j) => {
      const p = parsePolicy(j);
      const l = resolve(p, level);
      setPolicy(p);
      setLevel(l);
      setDials((d) => customDials(p, l, d)); // remembered dials that now equal the preset collapse to none
    }).catch(() => {});
  }, []);
  useEffect(() => { if (!repo && repos[0]) setRepo(active || repos[0].name); }, [repos]);
  const budgetOK = budget.trim() === "" || (!isNaN(+budget) && +budget >= 0);
  const defaultCap = settings?.work_cost_cap_usd ? String(settings.work_cost_cap_usd) : "No limit";
  const start = async (confirm = false) => {
    if (!objective.trim() || !repo || busy || !budgetOK) return;
    setBusy(true);
    setError("");
    try {
      const lvl = resolve(policy, level);
      const custom = customDials(policy, lvl, dials);
      const body: any = { repo, objective: objective.trim(), title: title.trim(), autonomy: lvl, confirm_budget: confirm, client_key: crypto.randomUUID?.() ?? String(Date.now()) };
      if (planner) body.planner_model = planner;
      if (effort) body.planner_effort = effort;
      if (custom) body.dials = custom;
      if (budget.trim() && +budget > 0) body.cost_cap_usd = +budget;
      const d = await post("/v1/work", body);
      localStorage.setItem("commission.repo", repo);
      saveForm(localStorage, { level: lvl, dials: custom, effort, budget });
      await reloadWorks();
      onClose();
      if (d?.work?.id) openItem("w:" + d.work.id);
    } catch (e: any) {
      if (e?.status === 409 && e.payload?.budget_warning) setWarn(e.payload.budget_warning);
      else setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="form">
      <label className="field"><span className="field-label">What should be done?</span>
        <textarea rows={5} autoFocus value={objective} onChange={(e) => setObjective(e.target.value)}
          placeholder="Describe the outcome you want. The master studies the project, asks what it has to, and writes a plan for you to approve."
          onKeyDown={(e) => { if (e.key === "Enter" && e.ctrlKey) start(); }} />
      </label>
      <label className="field"><span className="field-label">Project</span>
        <select value={repo} onChange={(e) => setRepo(e.target.value)}>
          {!repo && <option value="">Choose a project</option>}
          {repos.map((r) => <option key={r.name} value={r.name}>{r.title || r.name}</option>)}
        </select>
      </label>
      <div className="options-card">
        <div className="option-row">
          <div className="option-title" title="You can change this at any time while it works. Questions already waiting stay open.">
            <span className="field-label">How involved</span><span className="muted small">Change it any time while it works.</span>
          </div>
          <InvolvementControl policy={policy} level={level} dials={dials} engineer={engineer}
            onChange={(l, d) => { setLevel(l); setDials(d); }} />
        </div>
        <div className="option-row inline">
          <div className="option-title" title="The master reads your project, writes the plan and splits the work. It cannot change anything until you approve.">
            <span className="field-label">Master</span><span className="muted small">Reads your project and writes the plan.</span>
          </div>
          <select aria-label="Master" value={planner} onChange={(e) => setPlanner(e.target.value)}>
            <option value="">{settings?.work_planner_model ? `Default (${settings.work_planner_model})` : "Default"}</option>
            {models.filter((m) => m.tool === "claude").map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
          </select>
          <select aria-label="Care" title="How much care the master takes" value={effort} onChange={(e) => setEffort(e.target.value)}>
            {PLANNER_EFFORTS.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
          </select>
        </div>
        <div className="option-row inline">
          <div className="option-title" title="The commission pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.">
            <span className="field-label">Budget</span><span className="muted small">Asks before spending more.</span>
          </div>
          <span className="input-prefix"><span className="muted">$</span>
            <input className="short" aria-label="Budget in dollars" value={budget} onChange={(e) => setBudget(e.target.value)} placeholder={defaultCap} /></span>
        </div>
      </div>
      {!budgetOK && <ErrorLine text="The budget should be a number of dollars, like 20." />}
      <ErrorLine text={error} />
      {warn && <div className="banner wait">{warn}</div>}
      <div className="row end">
        {busy && <Spinner />}
        <Button kind="subtle" onClick={onClose}>Cancel</Button>
        {warn ? <Button kind="primary" onClick={() => start(true)}>Start anyway</Button>
          : <Button kind="primary" disabled={!objective.trim() || !repo || busy || !budgetOK} onClick={() => start()}>Start commission</Button>}
      </div>
    </div>
  );
}

/** How much care the master takes (ModelPick.efforts for Claude); the empty id is the default. */
const PLANNER_EFFORTS: [string, string][] = [["", "Default"], ["low", "Low"], ["medium", "Medium"], ["high", "High"], ["xhigh", "Extra high"], ["max", "Max"]];
