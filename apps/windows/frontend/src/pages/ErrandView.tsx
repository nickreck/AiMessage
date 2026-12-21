// An errand: its header strip, then the conversation (ChatPane.swift) or the agent's own terminal
// (TerminalPane.swift). Ctrl+Shift+E flips between them, as shift+cmd+e does on the Mac.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { attach, openURL, post, resizePayload } from "../api/client";
import { Button, ErrorLine, Markdown, Menu, Spinner } from "../components/ui";
import { Icon } from "../components/Icon";
import {
  backToPage, loadChatFor, openItem, present, repoTitle, session as findSession, sessionAction, setMode, showError, useStore,
} from "../store";
import {
  Answers, blocks, ChatMessage, ChatPart, ChatPermission, ChatQuestion, ChatState, emptyChat, messageText, permissionModeLabel,
  sourceLabel, stripSourceTag, toolFields, toolHeadline, toolResult, usageTotal,
} from "../logic/chat";
import { isChat, isWorkAgent, Session, taskStanding, workSelection } from "../logic/nav";
import { tokens } from "../logic/format";
import { tip } from "../keys";

const cost = (n: number) => (n > 0 && n < 0.01 ? "<$0.01" : `$${n.toFixed(2)}`);

function Header({ s, chat, showTerminal }: { s: Session; chat: ChatState; showTerminal: boolean }) {
  const models = useStore((st) => st.models);
  const modelID = chat.model || s.model;
  const modelName = models.find((m) => m.id === modelID)?.name ?? modelID ?? s.tool;
  const status = s.closed ? taskStanding(s.status, s.exited, true, s.pr_state ?? "").label
    : showTerminal ? taskStanding(s.status, s.exited, false, "").label
    : chat.exited ? "Exited" : chat.permissions.length ? "Waiting for you" : chat.working ? "Working" : "Ready";
  const tone = showTerminal
    ? (s.closed || s.exited ? "quiet" : s.status === "waiting" || s.status === "approval" ? "wait" : s.status === "working" ? "accent" : "good")
    : s.closed || chat.exited ? "quiet" : chat.permissions.length ? "wait" : chat.working ? "accent" : "good";
  const left = chat.contextWindow > 0 ? Math.max(0, Math.round(100 - (chat.context / chat.contextWindow) * 100)) : null;
  const restricted = isWorkAgent(s) || s.policy === "readonly";
  const git = s.git ?? {};
  return (
    <div className="session-header">
      <div className="session-identity">
        <span className={`avatar tone-bg-${tone}`}><Icon name={showTerminal ? "terminal" : "chat"} size={14} /></span>
        <div>
          <div className="session-name">
            <b>{s.name || "Conversation"}</b>
            {s.role === "manager" && <span className="pill tone-accent">Master</span>}
            {s.role === "worker" && <span className="pill tone-accent">Builder</span>}
            {s.role === "reviewer" && <span className="pill tone-accent">Reviewer</span>}
            {s.role === "quick" && <span className="pill tone-quiet">Quick</span>}
          </div>
          <div className="muted small session-sub">
            <span className={`dot tone-bg-${tone}`} />{status}{chat.working && <Spinner size={9} />}
            {s.repo && <> · {repoTitle(s.repo)}</>}
            {s.branch && <> · <Icon name="branch" size={11} /> {s.branch}</>}
            {git?.dirty ? <> · {git.changed ?? ""} changed</> : null}
          </div>
        </div>
      </div>
      {!showTerminal && (
        <div className="session-metrics mono">
          <span title="Cost of this conversation at list prices">{cost(chat.costUSD)}</span>
          {usageTotal(chat.usage) > 0 && <span title="Tokens used in this conversation">{tokens(usageTotal(chat.usage))} tokens</span>}
          {left != null && <span title="How much of the context window is left" className={left < 15 ? "tone-text-bad" : left < 30 ? "tone-text-wait" : ""}>{left}% context left</span>}
        </div>
      )}
      <div className="session-controls">
        {modelName && <span className="pill tone-quiet" title="Model">{modelName}</span>}
        {!showTerminal && chat.permissionMode && <span className="pill tone-quiet" title="Permission mode">{restricted ? "Read-only" : permissionModeLabel(chat.permissionMode)}</span>}
        {s.pr_url && <Button small kind="subtle" icon="pull" onClick={() => openURL(s.pr_url!)} title="Open the pull request">#{s.pr_number}</Button>}
        {s.work_id && <Button small kind="subtle" icon="clipboard" onClick={() => openItem(workSelection(s.work_id!))}>Commission</Button>}
        {!restricted && !s.closed && (
          <Button small icon={showTerminal ? "chat" : "terminal"} title={tip(showTerminal ? "Show as chat" : "Show the terminal", "view")}
            onClick={() => setMode(s.id, showTerminal ? "chat" : "terminal")}>{showTerminal ? "Chat" : "Terminal"}</Button>
        )}
        <Menu icon="more" title="Errand" align="right" items={s.closed ? [
          { label: "Reopen", icon: "refresh", onClick: () => sessionAction(s.id, "reopen") },
        ] : [
          { label: "Retry", icon: "refresh", onClick: () => sessionAction(s.id, "retry") },
          { label: "Stop the agent", icon: "stop", onClick: () => sessionAction(s.id, "kill") },
          { separator: true, label: "" },
          { label: "Close errand", icon: "x", danger: true, onClick: () => present({ kind: "confirm", title: "Close this errand?", message: "The agent stops and the errand moves to Done. Its branch and worktree are cleaned up once they hold no unsaved work.", action: "Close errand", destructive: true, run: async () => { await sessionAction(s.id, "close"); backToPage(); } }) },
        ]} />
      </div>
    </div>
  );
}

function ToolRow({ part }: { part: ChatPart }) {
  const [open, setOpen] = useState(false);
  const head = toolHeadline(part.input, part.summary);
  const fields = toolFields(part.input);
  return (
    <div className="tool">
      <button className={"tool-row" + (part.done && part.is_error ? " error" : "")} onClick={() => setOpen(!open)} aria-expanded={open}>
        {part.done ? <Icon name={part.is_error ? "x-circle" : "check-circle"} size={14} className={part.is_error ? "tone-text-bad" : "tone-text-good"} /> : <Spinner size={12} />}
        <b>{part.tool}</b>
        {head.text && <span className={"muted ellipsis " + (head.mono ? "mono" : "")}>{head.text}</span>}
        <Icon name={open ? "chevron-up" : "chevron-down"} size={11} className="faint" />
      </button>
      {open && (
        <div className="tool-detail">
          {fields ? fields.map((f, i) => <ToolField key={i} label={f.label} value={f.value} mono={f.mono} />) : part.input ? <ToolField label="Input" value={part.input} mono /> : null}
          {part.result ? <ToolField label={part.is_error ? "Error" : "Result"} value={toolResult(part.result)} mono error={part.is_error} />
            : !part.done ? <span className="muted small">Running…</span> : null}
          {!part.input && !part.result && part.done && <span className="muted small">Nothing to show</span>}
          {part.tool_id && <span className="faint mono tiny">ID {part.tool_id}</span>}
        </div>
      )}
    </div>
  );
}

function ToolField({ label, value, mono, error }: { label: string; value: string; mono: boolean; error?: boolean }) {
  return (
    <div className="tool-field">
      <div className={"tool-field-label" + (error ? " tone-text-bad" : "")}>
        {label.toUpperCase()}
        {mono && <button className="icon-btn tiny" title="Copy" onClick={() => navigator.clipboard?.writeText(value)}><Icon name="copy" size={12} /></button>}
      </div>
      {mono ? <pre className={"code-box" + (error ? " tone-text-bad" : "")}>{value}</pre> : <div>{value}</div>}
    </div>
  );
}

function ToolGroup({ calls }: { calls: ChatPart[] }) {
  const [open, setOpen] = useState(true);
  if (calls.length === 1) return <ToolRow part={calls[0]} />;
  const running = calls.filter((c) => !c.done).length, failed = calls.filter((c) => c.done && c.is_error).length;
  return (
    <div className="tool-group">
      <button className="tool-group-head" onClick={() => setOpen(!open)}>
        <Icon name={open ? "chevron-down" : "chevron-right"} size={11} />
        <span className="muted small">{calls.length} operations</span>
        {running > 0 && <span className="muted small">{running} running</span>}
        {failed > 0 && <span className="tone-text-bad small">{failed} failed</span>}
      </button>
      {open && <div className="tool-group-body">{calls.map((c, i) => <ToolRow key={c.tool_id || i} part={c} />)}</div>}
    </div>
  );
}

function Message({ m }: { m: ChatMessage }) {
  const mine = m.role === "user";
  if (m.role === "system") return <div className="system-line">{messageText(m)}</div>;
  const source = mine ? sourceLabel(m.source) : null;
  if (source) {
    const text = stripSourceTag(messageText(m));
    return (
      <div className="source-row">
        <div className="muted small"><Icon name={m.source === "system" ? "gear" : "chevron-right"} size={12} /> {source}</div>
        {text ? <Markdown text={text} /> : <span className="muted small">(no text)</span>}
      </div>
    );
  }
  return (
    <div className={"msg " + (mine ? "mine" : "theirs")}>
      {blocks(m.parts).map((b) => {
        if (b.kind === "group") return <ToolGroup key={b.id} calls={b.calls} />;
        const p = m.parts[b.index];
        if (p.type === "text") return <div key={b.index} className={"bubble " + (mine ? "bubble-mine" : "bubble-theirs")}>{mine ? <span className="pre-wrap">{p.text}</span> : <Markdown text={p.text ?? ""} />}</div>;
        if (p.type === "image" || p.type === "file") return <div key={b.index} className="attachment-chip"><Icon name="paperclip" size={12} /> {p.name || p.path || p.type}</div>;
        return null;
      })}
    </div>
  );
}

export function PermissionCard({ p, allow, deny }: { p: ChatPermission; allow: () => void; deny: () => void }) {
  return (
    <div className="permission-card">
      <Icon name="hand" size={18} className="tone-text-wait" />
      <div className="grow">
        <b>Wants to use {p.tool}</b>
        {p.summary && <div className="mono muted small ellipsis2">{p.summary}</div>}
      </div>
      <Button onClick={deny}>Deny</Button>
      <Button kind="primary" onClick={allow}>Allow</Button>
    </div>
  );
}

export function QuestionCard({ questions, submit, skip, decide, context, skipLabel = "Skip" }: {
  questions: ChatQuestion[]; submit: (a: Record<string, string>) => void; skip?: () => void; decide?: () => void; context?: string; skipLabel?: string;
}) {
  const [answers, setAnswers] = useState(() => new Answers());
  const change = (f: (a: Answers) => void) => setAnswers((prev) => { const a = prev.clone(); f(a); return a; });
  return (
    <div className="question-card">
      <div className="row">
        <Icon name="question" size={18} className="sender" />
        <b className="grow">{questions.length > 1 ? "A few questions" : "A question"}</b>
        {skip && <Button kind="subtle" small onClick={skip}>{skipLabel}</Button>}
      </div>
      {context && <div className="muted">{context}</div>}
      {questions.map((q) => (
        <div key={q.question} className="question">
          <div className="row">
            {q.header && <span className="q-header">{q.header}</span>}
            <span className="q-text">{q.question}</span>
          </div>
          {q.multi_select && <div className="muted small">Pick any that apply</div>}
          {(q.options ?? []).map((o) => {
            const on = answers.isPicked(q, o.label);
            return (
              <button key={o.label} className={"option" + (on ? " on" : "")} onClick={() => change((a) => a.pick(q, o.label))} role={q.multi_select ? "checkbox" : "radio"} aria-checked={on}>
                <span className={"option-mark " + (q.multi_select ? "square" : "round") + (on ? " on" : "")} />
                <span><span>{o.label}</span>{o.description && o.description !== o.label && <span className="muted small block">{o.description}</span>}</span>
              </button>
            );
          })}
          <input className="other" placeholder={(q.options ?? []).length ? "Something else" : "Your answer"} value={answers.other[q.question] ?? ""}
            onChange={(e) => { const v = e.target.value; change((a) => a.write(q, v)); }} />
        </div>
      ))}
      <div className="row end">
        {decide && <Button onClick={decide} title="Leave this one to the master">You decide</Button>}
        <Button kind="primary" disabled={!answers.complete(questions)} onClick={() => submit(answers.reply(questions))}>Send answers</Button>
      </div>
    </div>
  );
}

function Composer({ s, working, disabled, placeholder }: { s: Session; working: boolean; disabled: boolean; placeholder: string }) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => ref.current?.focus(), [s.id]);
  const send = async () => {
    const t = text.trim();
    if (!t || sending) return;
    setSending(true);
    try {
      await post(`/v1/sessions/${s.id}/chat/send`, { text: t });
      setText("");
    } catch (e) {
      showError(e);
    } finally {
      setSending(false);
    }
  };
  return (
    <div className="composer">
      <textarea ref={ref} rows={1} value={text} disabled={disabled} placeholder={placeholder}
        onChange={(e) => { setText(e.target.value); e.target.style.height = "auto"; e.target.style.height = Math.min(220, e.target.scrollHeight) + "px"; }}
        onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send(); } }} />
      {working ? (
        <button className="send-btn stop" title="Stop the agent's turn" aria-label="Stop" onClick={() => post(`/v1/sessions/${s.id}/chat/interrupt`).catch(showError)}><Icon name="stop" size={14} /></button>
      ) : (
        <button className="send-btn" title="Send (Enter)" aria-label="Send" disabled={!text.trim() || disabled} onClick={send}><Icon name="send" size={15} /></button>
      )}
    </div>
  );
}

function ChatView({ s }: { s: Session }) {
  const chat = useStore((st) => st.chats[s.id]) ?? emptyChat();
  const scroller = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  useEffect(() => {
    loadChatFor(s.id, true);
  }, [s.id]);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [chat.messages, chat.permissions, chat.working]);
  const answer = (p: ChatPermission, body: Record<string, unknown>) => post(`/v1/sessions/${s.id}/chat/permission`, { id: p.id, ...body }).catch(showError);
  const readOnly = s.closed;
  const lastMine = useMemo(() => [...chat.messages].reverse().find((m) => m.role === "user" && !m.source), [chat.messages]);
  return (
    <>
      <div className="thread" ref={scroller} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60; }}>
        <div className="thread-inner">
          {!chat.loaded ? <div className="empty-state"><Spinner size={20} /></div>
            : chat.messages.length === 0 ? (
              <div className="empty-state">
                <h3>Say something to start</h3>
                <p className="muted">Enter sends. Shift+Enter adds a line.</p>
              </div>
            ) : chat.messages.map((m) => <Message key={m.id} m={m} />)}
          {lastMine?.delivered && !chat.working && chat.messages[chat.messages.length - 1]?.id === lastMine.id && <div className="delivered">Delivered</div>}
          {chat.working && !chat.permissions.length && <div className="typing"><span /><span /><span /></div>}
          {chat.permissions.map((p) =>
            p.questions?.length ? (
              <QuestionCard key={p.id} questions={p.questions} submit={(a) => answer(p, { answers: a })} skip={() => answer(p, { allow: false })} />
            ) : (
              <PermissionCard key={p.id} p={p} allow={() => answer(p, { allow: true })} deny={() => answer(p, { allow: false })} />
            ),
          )}
          {chat.exited && !readOnly && (
            <div className="exit-card">
              <span>The agent exited (code {chat.exitCode})</span>
              <Button small onClick={() => sessionAction(s.id, "reopen")}>Reopen</Button>
              <Button small onClick={() => sessionAction(s.id, "retry")}>Retry</Button>
            </div>
          )}
        </div>
      </div>
      {readOnly ? (
        <div className="closed-bar muted">This errand is done ({taskStanding(s.status, s.exited, true, s.pr_state ?? "").label.toLowerCase()}). <Button kind="link" small onClick={() => sessionAction(s.id, "reopen")}>Reopen</Button></div>
      ) : (
        <Composer s={s} working={chat.working} disabled={chat.exited}
          placeholder={s.role === "worker" ? "Message the builder (the master sees it too)" : "Message " + (s.name || "the agent")} />
      )}
    </>
  );
}

function TerminalView({ s }: { s: Session }) {
  const host = useRef<HTMLDivElement>(null);
  const [error, setError] = useState("");
  const [exited, setExited] = useState<number | null>(null);
  useEffect(() => {
    if (!host.current) return;
    const cs = getComputedStyle(document.documentElement);
    const term = new Terminal({
      fontFamily: "'Cascadia Mono', 'Cascadia Code', Consolas, monospace", fontSize: 13, cursorBlink: true, allowProposedApi: true,
      theme: { background: cs.getPropertyValue("--term-bg").trim() || "#1f1f1f", foreground: cs.getPropertyValue("--term-fg").trim() || "#e8e8e8" },
      scrollback: 5000,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host.current);
    fit.fit();
    const enc = new TextEncoder();
    let conn: Awaited<ReturnType<typeof attach>> | null = null;
    let closed = false;
    attach(`/v1/sessions/${s.id}/attach`, (type, payload) => {
      if (type === "S") { term.reset(); term.write(payload); }
      else if (type === "O") term.write(payload);
      else if (type === "X") setExited(new DataView(payload.buffer, payload.byteOffset, payload.byteLength).getInt32(0));
    }, (reason) => { if (!closed) setError(reason || "The terminal closed."); }).then((c) => {
      conn = c;
      c.send("R", resizePayload(term.cols, term.rows));
    });
    const data = term.onData((d) => conn?.send("I", enc.encode(d)));
    const binary = term.onBinary((d) => conn?.send("I", Uint8Array.from(d, (ch) => ch.charCodeAt(0))));
    const resize = term.onResize(({ cols, rows }) => conn?.send("R", resizePayload(cols, rows)));
    const ro = new ResizeObserver(() => { try { fit.fit(); } catch { /* hidden */ } });
    ro.observe(host.current);
    term.focus();
    return () => {
      closed = true;
      ro.disconnect();
      data.dispose(); binary.dispose(); resize.dispose();
      conn?.close();
      term.dispose();
    };
  }, [s.id]);
  return (
    <div className="terminal-pane">
      <div className="terminal-host" ref={host} />
      {(error || exited != null) && (
        <div className="terminal-banner">
          <span>{exited != null ? `The agent exited (code ${exited})` : error}</span>
          {!s.closed && <Button small onClick={() => sessionAction(s.id, "retry")}>Retry</Button>}
        </div>
      )}
    </div>
  );
}

export function ErrandView({ id }: { id: string }) {
  const s = useStore((st) => st.sessions.find((x) => x.id === id) ?? st.closedTasks.find((x) => x.id === id));
  const chat = useStore((st) => st.chats[id]) ?? emptyChat();
  if (!s) {
    return (
      <div className="empty-state">
        <h3>This errand is not open</h3>
        <ErrorLine text={findSession(id) ? "" : "It may have been closed or forgotten."} />
        <Button onClick={backToPage}>Back to work</Button>
      </div>
    );
  }
  const terminal = !isChat(s) && !s.closed;
  return (
    <div className="errand">
      <Header s={s} chat={chat} showTerminal={terminal} />
      {terminal ? <TerminalView key={s.id + ":t"} s={s} /> : <ChatView key={s.id + ":c"} s={s} />}
    </div>
  );
}
