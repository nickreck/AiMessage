// Settings (SettingsView.swift), the parts this first Windows version covers: General, Appearance and Projects.
import { useState } from "react";
import { canChooseFolder, chooseFolder, del, patch, post } from "../api/client";
import { Button, ErrorLine, Field, Segmented } from "../components/ui";
import { Icon } from "../components/Icon";
import { reloadRepos, reloadSettings, setSetting, showError, useStore } from "../store";
import { applyTheme, Scheme } from "../theme";
import { DEFAULT_KEYS, label } from "../keys";

type Tab = "general" | "appearance" | "projects";

export function SettingsSheet({ tab: initial }: { tab?: string }) {
  const [tab, setTab] = useState<Tab>((initial as Tab) || "general");
  return (
    <div className="settings">
      <nav className="settings-nav">
        {([["general", "General", "gear"], ["appearance", "Appearance", "palette"], ["projects", "Projects", "folder"]] as [Tab, string, string][]).map(([k, t, i]) => (
          <button key={k} className={tab === k ? "on" : ""} onClick={() => setTab(k)}><Icon name={i} size={16} /> {t}</button>
        ))}
      </nav>
      <div className="settings-body">
        {tab === "general" && <General />}
        {tab === "appearance" && <Appearance />}
        {tab === "projects" && <Projects />}
      </div>
    </div>
  );
}

function General() {
  const s = useStore((st) => st.settings);
  const models = useStore((st) => st.models);
  return (
    <div className="form">
      <Field label="Who uses Guild here?" hint="A domain expert sees no keyboard hints (every key still works), and the master asks only business questions and explains technical consequences in plain words.">
        <Segmented ariaLabel="Audience" value={s?.audience === "domain_expert" ? "domain_expert" : "engineer"} onChange={(v) => setSetting("audience", v)}
          options={[{ value: "engineer", label: "Engineer" }, { value: "domain_expert", label: "Domain expert" }]} />
      </Field>
      <Field label="Default model" hint="Used by new errands that do not pick one.">
        <select value={s?.model ?? ""} onChange={(e) => setSetting("model", e.target.value)}>
          <option value="">The agent's own default</option>
          {models.map((m) => <option key={m.tool + m.id} value={m.id}>{m.name}</option>)}
        </select>
      </Field>
      <Field label="New errands open as">
        <Segmented ariaLabel="New errands open as" value={s?.session_view === "terminal" ? "terminal" : "chat"} onChange={(v) => setSetting("session_view", v)}
          options={[{ value: "chat", label: "Chat" }, { value: "terminal", label: "Terminal" }]} />
      </Field>
      <label className="check"><input type="checkbox" checked={s?.notify !== false} onChange={(e) => setSetting("notify", String(e.target.checked))} /> Notify me when something needs me and Guild is in the background</label>
      <Field label="Folder for your projects" hint="Where projects added from a web address are copied.">
        <ReposDir value={s?.repos_dir ?? ""} />
      </Field>
    </div>
  );
}

function ReposDir({ value }: { value: string }) {
  const [draft, setDraft] = useState(value);
  const save = (v: string) => v !== value && setSetting("repos_dir", v);
  return (
    <div className="input-with-button">
      <input value={draft} onChange={(e) => setDraft(e.target.value)} onBlur={() => save(draft)} placeholder="C:\Users\you\Projects" />
      {canChooseFolder() && (
        <Button icon="folder" onClick={async () => {
          try {
            const dir = await chooseFolder("Folder for your projects", draft);
            if (dir) { setDraft(dir); save(dir); }
          } catch (e) { showError(e); }
        }}>Browse…</Button>
      )}
    </div>
  );
}

function Appearance() {
  const s = useStore((st) => st.settings);
  const schemes: Scheme[] = s?.schemes ?? [];
  const active = s?.active_scheme || "system";
  const use = async (name: string) => {
    if (await setSetting("active_scheme", name)) applyTheme(schemes.find((x) => x.name === name));
  };
  return (
    <div className="form">
      <p className="muted">The window and every terminal take their colours from a scheme. System follows Windows' light or dark mode.</p>
      <div className="scheme-grid">
        {schemes.map((sc) => (
          <button key={sc.name} className={"scheme" + (sc.name === active ? " on" : "")} onClick={() => use(sc.name)} aria-pressed={sc.name === active}>
            <span className="scheme-swatch" style={{ background: sc.background || "linear-gradient(135deg,#fff 50%,#202020 50%)" }}>
              {[sc.foreground, sc.accent, sc.warning, sc.danger].filter(Boolean).map((c, i) => <span key={i} style={{ background: c }} />)}
            </span>
            <span>{sc.name[0].toUpperCase() + sc.name.slice(1)}</span>
          </button>
        ))}
      </div>
      <p className="muted small">Making your own schemes is in the Mac app for now; schemes saved there show up here.</p>
    </div>
  );
}

function Projects() {
  const repos = useStore((st) => st.repos);
  const [path, setPath] = useState("");
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const add = async () => {
    const p = path.trim();
    if (!p) return;
    setBusy(true);
    setError("");
    try {
      const isURL = /^(https?:\/\/|git@)/.test(p);
      await post("/v1/repos", isURL ? { url: p, title: title.trim() } : { path: p, title: title.trim() });
      setPath("");
      setTitle("");
      await reloadRepos();
      await reloadSettings();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="form">
      <div className="project-list">
        {repos.length === 0 && <div className="muted">No projects yet. Add a folder that holds a git repository, or a web address to copy one.</div>}
        {repos.map((r) => (
          <div key={r.name} className="project-row">
            <Icon name="folder" size={16} />
            {editing === r.name ? (
              <input autoFocus value={draft} onChange={(e) => setDraft(e.target.value)}
                onKeyDown={async (e) => {
                  if (e.key === "Enter") { try { await patch(`/v1/repos/${encodeURIComponent(r.name)}`, { title: draft.trim() }); await reloadRepos(); } catch (x) { showError(x); } setEditing(null); }
                  if (e.key === "Escape") setEditing(null);
                }} />
            ) : (
              <div className="grow"><b>{r.title || r.name}</b><div className="muted small mono ellipsis">{r.path}</div></div>
            )}
            <button className="icon-btn" title="Rename" aria-label={`Rename ${r.title || r.name}`} onClick={() => { setEditing(r.name); setDraft(r.title || r.name); }}><Icon name="pencil" size={14} /></button>
            <button className="icon-btn" title="Remove from the list" aria-label={`Remove ${r.title || r.name}`} onClick={async () => { try { await del(`/v1/repos/${encodeURIComponent(r.name)}`); await reloadRepos(); } catch (x) { showError(x); } }}><Icon name="trash" size={14} /></button>
          </div>
        ))}
      </div>
      <h3>Add a project</h3>
      <Field label="Folder or web address" hint={canChooseFolder() ? "Browse picks a folder on this PC; paste a web address to copy a project from GitHub." : undefined}>
        <div className="input-with-button">
          <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="C:\code\my-app or https://github.com/owner/repo"
            onKeyDown={(e) => { if (e.key === "Enter") add(); }} />
          {canChooseFolder() && (
            <Button icon="folder" onClick={async () => {
              try {
                const dir = await chooseFolder("Choose a project folder", /^[a-z]:\\/i.test(path) ? path : "");
                if (dir) { setPath(dir); setError(""); }
              } catch (e) { showError(e); }
            }}>Browse…</Button>
          )}
        </div>
      </Field>
      <Field label="Call it"><input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Optional" /></Field>
      <ErrorLine text={error} />
      <div className="row end"><Button kind="primary" disabled={!path.trim() || busy} onClick={add}>Add project</Button></div>
      <p className="muted small">Removing a project only takes it off the list. The folder and its work stay where they are.</p>
    </div>
  );
}

export function HelpSheet() {
  const rows: [string, string][] = [
    ["new", "New errand"], ["quick", "Quick errand"], ["new_job", "New commission"], ["back", "Back to the work page"],
    ["next", "Next commission or errand"], ["prev", "Previous commission or errand"], ["view", "Switch an errand between chat and terminal"],
    ["search", "Search the work page"], ["settings", "Settings"],
  ];
  return (
    <table className="keys-table">
      <tbody>
        {rows.map(([a, t]) => <tr key={a}><td>{t}</td><td>{(DEFAULT_KEYS[a] ?? []).map((b) => <kbd key={b}>{label(b)}</kbd>)}</td></tr>)}
        <tr><td>Open the 1st to 9th item on the bar</td><td><kbd>Ctrl+1</kbd> … <kbd>Ctrl+9</kbd></td></tr>
        <tr><td>Close a sheet or panel</td><td><kbd>Esc</kbd></td></tr>
      </tbody>
    </table>
  );
}
