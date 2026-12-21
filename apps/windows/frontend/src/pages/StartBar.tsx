// The ways to start (StartBar.swift): New commission, Quick errand and New errand. The page shows them
// as buttons; the toolbar, short of room, as one menu.
import { useEffect, useRef, useState } from "react";
import { get } from "../api/client";
import { Button, ErrorLine, Popover, Spinner } from "../components/ui";
import { Icon } from "../components/Icon";
import { createSession, openItem, present, repoTitle, useStore } from "../store";
import { tip } from "../keys";
import type { Model, Repo } from "../store";

const remembered = (k: string) => localStorage.getItem(k) ?? "";
const remember = (k: string, v: string) => localStorage.setItem(k, v);

export function ProjectSelect({ value, onChange, repos, allowNone }: { value: string; onChange: (v: string) => void; repos: Repo[]; allowNone?: boolean }) {
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} aria-label="Project">
      {allowNone && <option value="">No project</option>}
      {!allowNone && !value && <option value="">Choose a project</option>}
      {repos.map((r) => <option key={r.name} value={r.name}>{r.title || r.name}</option>)}
    </select>
  );
}

export function ModelSelect({ value, onChange, models, label = "Default model" }: { value: string; onChange: (v: string) => void; models: Model[]; label?: string }) {
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} aria-label="Model">
      <option value="">{label}</option>
      {models.map((m) => <option key={m.tool + m.id} value={m.id}>{m.name}{m.tool !== "claude" ? ` (${m.tool})` : ""}</option>)}
    </select>
  );
}

export function useDefaultRepo(key: string): [string, (v: string) => void] {
  const repos = useStore((s) => s.repos);
  const active = useStore((s) => s.activeRepo);
  const [repo, setRepo] = useState(remembered(key));
  useEffect(() => {
    if (!repo || !repos.some((r) => r.name === repo)) setRepo(repos.some((r) => r.name === active) ? active : repos[0]?.name ?? "");
  }, [repos, active]);
  return [repo, (v) => { setRepo(v); remember(key, v); }];
}

/** Quick errand: describe the problem, pick the project and model, and one agent works on it in the background. */
export function QuickErrandPanel({ onDone }: { onDone: () => void }) {
  const repos = useStore((s) => s.repos);
  const models = useStore((s) => s.models);
  const [repo, setRepo] = useDefaultRepo("quick.repo");
  const [model, setModel] = useState(remembered("quick.model"));
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [budget, setBudget] = useState("");
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => ref.current?.focus(), []);
  const canStart = !busy && !!repo && !!prompt.trim();
  const start = async (confirm = false) => {
    if (!canStart) return;
    setBusy(true);
    setError("");
    const tool = models.find((m) => m.id === model)?.tool ?? "auto";
    const out = await createSession({ repo, model, tool, name: "", prompt: prompt.trim(), new_branch: true, mode: "chat", role: "quick" }, confirm);
    setBusy(false);
    if (out.ok) {
      setPrompt("");
      onDone();
    } else {
      setError(out.error);
      setBudget(out.budget ?? "");
    }
  };
  return (
    <div className="panel">
      <h3>Quick errand</h3>
      <textarea ref={ref} rows={4} placeholder="What is the problem?" value={prompt} onChange={(e) => setPrompt(e.target.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); start(); } }} />
      <div className="row">
        <ProjectSelect value={repo} onChange={setRepo} repos={repos} />
        <ModelSelect value={model} onChange={(v) => { setModel(v); remember("quick.model", v); }} models={models} />
      </div>
      <div className="muted small">Runs in the background</div>
      <ErrorLine text={error} />
      <div className="row end">
        {busy && <Spinner />}
        {budget ? <Button kind="primary" onClick={() => start(true)}>Start anyway</Button> : <Button kind="primary" disabled={!canStart} onClick={() => start()}>Start</Button>}
      </div>
    </div>
  );
}

export function StartButtons() {
  const [quick, setQuick] = useState(false);
  return (
    <div className="start-bar">
      <Button kind="primary" icon="clipboard" title={tip("Plan, build and check a piece of work", "new_job")} onClick={() => present({ kind: "newCommission" })}>New commission</Button>
      <span className="menu-wrap">
        <Button icon="bolt" className="popover-anchor-right quick-button" title={tip("One agent on a project, with the model you pick", "quick")} onClick={() => setQuick((q) => !q)}>Quick errand</Button>
        <Popover open={quick} onClose={() => setQuick(false)} width={360} align="right"><QuickErrandPanel onDone={() => setQuick(false)} /></Popover>
      </span>
      <Button icon="chat" title={tip("An errand you set up step by step: project, branch, model, chat or terminal", "new")} onClick={() => present({ kind: "newErrand" })}>New errand</Button>
    </div>
  );
}

/** The toolbar's start menu, with the quick errand panel under it. */
export function StartMenu() {
  const [menu, setMenu] = useState(false);
  const [quick, setQuick] = useState(false);
  return (
    <span className="menu-wrap">
      <button className="icon-btn popover-anchor-left" title="Start a commission or an errand" aria-label="Start" onClick={() => setMenu((m) => !m)}>
        <Icon name="plus" size={18} />
      </button>
      <Popover open={menu} onClose={() => setMenu(false)}>
        <div className="menu" role="menu">
          <button className="menu-item" role="menuitem" onClick={() => { setMenu(false); present({ kind: "newCommission" }); }}><span className="menu-check"><Icon name="clipboard" size={14} /></span>New commission…</button>
          <button className="menu-item" role="menuitem" onClick={() => { setMenu(false); setQuick(true); }}><span className="menu-check"><Icon name="bolt" size={14} /></span>Quick errand…</button>
          <button className="menu-item" role="menuitem" onClick={() => { setMenu(false); present({ kind: "newErrand" }); }}><span className="menu-check"><Icon name="chat" size={14} /></span>New errand…</button>
        </div>
      </Popover>
      <Popover open={quick} onClose={() => setQuick(false)} width={360}><QuickErrandPanel onDone={() => setQuick(false)} /></Popover>
    </span>
  );
}

/** New errand: the Mac app's five questions (repo, branch, model and effort, how it runs, a name) on one sheet. */
export function NewErrandSheet({ onClose }: { onClose: () => void }) {
  const repos = useStore((s) => s.repos);
  const models = useStore((s) => s.models);
  const sessionView = useStore((s) => s.settings?.session_view || "chat");
  const [repo, setRepo] = useDefaultRepo("errand.repo");
  const [branches, setBranches] = useState<string[]>([]);
  const [branch, setBranch] = useState("");
  const [model, setModel] = useState(remembered("errand.model"));
  const [effort, setEffort] = useState("");
  const [mode, setMode] = useState<"chat" | "terminal">(sessionView === "terminal" ? "terminal" : "chat");
  const [name, setName] = useState("");
  const [prompt, setPrompt] = useState("");
  const [background, setBackground] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [budget, setBudget] = useState("");
  useEffect(() => {
    setBranches([]);
    setBranch("");
    if (!repo) return;
    get(`/v1/repos/${encodeURIComponent(repo)}/branches`).then((r) => setBranches(r.branches ?? [])).catch(() => {});
  }, [repo]);
  const start = async (confirm = false) => {
    setBusy(true);
    setError("");
    const tool = models.find((m) => m.id === model)?.tool ?? "auto";
    const out = await createSession({
      repo, model, tool, effort, name: name.trim(), prompt: prompt.trim(), base: branch, branch: "", new_branch: true,
      no_repo: !repo, mode,
    }, confirm);
    setBusy(false);
    if (out.ok) {
      onClose();
      if (!background) openItem(out.id);
    } else {
      setError(out.error);
      setBudget(out.budget ?? "");
    }
  };
  return (
    <div className="form">
      <div className="grid-2">
        <label className="field"><span className="field-label">Project</span><ProjectSelect value={repo} onChange={setRepo} repos={repos} allowNone /></label>
        <label className="field"><span className="field-label">Start from</span>
          <select value={branch} onChange={(e) => setBranch(e.target.value)} disabled={!repo}>
            <option value="">The default branch</option>
            {branches.map((b) => <option key={b} value={b}>{b}</option>)}
          </select>
        </label>
        <label className="field"><span className="field-label">Model</span><ModelSelect value={model} onChange={(v) => { setModel(v); remember("errand.model", v); }} models={models} /></label>
        <label className="field"><span className="field-label">Effort</span>
          <select value={effort} onChange={(e) => setEffort(e.target.value)}>
            <option value="">Default</option><option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option><option value="xhigh">Extra high</option>
          </select>
        </label>
      </div>
      <label className="field"><span className="field-label">How it runs</span>
        <div className="segmented" role="radiogroup">
          <button role="radio" aria-checked={mode === "chat"} className={mode === "chat" ? "on" : ""} onClick={() => setMode("chat")}>Chat</button>
          <button role="radio" aria-checked={mode === "terminal"} className={mode === "terminal" ? "on" : ""} onClick={() => setMode("terminal")}>Terminal</button>
        </div>
      </label>
      <label className="field"><span className="field-label">Name</span>
        <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Leave empty and the agent names it" />
      </label>
      <label className="field"><span className="field-label">First message</span>
        <textarea rows={4} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder="What should the agent do? (optional)" />
      </label>
      <label className="check"><input type="checkbox" checked={background} onChange={(e) => setBackground(e.target.checked)} /> Start in the background</label>
      <ErrorLine text={error} />
      <div className="row end">
        {busy && <Spinner />}
        <Button kind="subtle" onClick={onClose}>Cancel</Button>
        {budget ? <Button kind="primary" onClick={() => start(true)}>Start anyway</Button> : <Button kind="primary" disabled={busy} onClick={() => start()}>Start errand</Button>}
      </div>
    </div>
  );
}

export const projectTitle = repoTitle;
