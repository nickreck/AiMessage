import { useEffect } from "react";
import { HintBar, Toasts, Toolbar, WorkBar } from "./components/Chrome";
import { Button, Sheet } from "./components/ui";
import {
  backToPage, dismiss, getState, jump, present, setMode, setState, start, step, useStore, session,
} from "./store";
import { WorkPage } from "./pages/WorkPage";
import { ErrandView } from "./pages/ErrandView";
import { CommissionView, NewCommissionSheet } from "./pages/CommissionView";
import { NewErrandSheet } from "./pages/StartBar";
import { HelpSheet, SettingsSheet } from "./pages/Settings";
import { applyTheme } from "./theme";
import { bound, typing } from "./keys";
import { isChat, isWorkAgent } from "./logic/nav";

function Sheets() {
  const sheet = useStore((s) => s.sheet);
  if (!sheet) return null;
  switch (sheet.kind) {
    case "newCommission": return <Sheet title="New commission" onClose={dismiss} width={640}><NewCommissionSheet onClose={dismiss} prefill={sheet.prefill} /></Sheet>;
    case "newErrand": return <Sheet title="New errand" onClose={dismiss} width={600}><NewErrandSheet onClose={dismiss} /></Sheet>;
    case "settings": return <Sheet title="Settings" onClose={dismiss} width={760}><SettingsSheet tab={sheet.tab} /></Sheet>;
    case "help": return <Sheet title="Keyboard shortcuts" onClose={dismiss} width={520}><HelpSheet /></Sheet>;
    case "confirm": return (
      <Sheet title={sheet.title} onClose={dismiss} width={440} footer={<>
        <Button kind="subtle" onClick={dismiss}>Cancel</Button>
        <Button kind={sheet.destructive ? "danger" : "primary"} onClick={async () => { dismiss(); await sheet.run(); }}>{sheet.action}</Button>
      </>}><p>{sheet.message}</p></Sheet>
    );
  }
}

function Content() {
  const showingPage = useStore((s) => s.showingPage);
  const open = useStore((s) => s.open);
  const loaded = useStore((s) => s.loaded);
  const connected = useStore((s) => s.connected);
  const loadError = useStore((s) => s.loadError);
  if (loaded && !connected && loadError) {
    return (
      <div className="empty-state">
        <h3>Guild is not running</h3>
        <p className="muted">{loadError}</p>
        <p className="muted small">The app starts the Guild daemon by itself; if it cannot, run <code>guild doctor</code> in a terminal.</p>
        <Button kind="primary" onClick={() => location.reload()}>Try again</Button>
      </div>
    );
  }
  if (showingPage || !open) return <WorkPage />;
  if (open.kind === "work") return <CommissionView id={open.id} />;
  return <ErrandView id={open.id} />;
}

export default function App() {
  const scheme = useStore((s) => s.settings?.active_scheme);
  const schemes = useStore((s) => s.settings?.schemes);
  const showingPage = useStore((s) => s.showingPage);
  useEffect(() => start(), []);
  useEffect(() => applyTheme((schemes ?? []).find((x: any) => x.name === scheme)), [scheme, schemes]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const s = getState();
      if (s.sheet) return;
      if (bound(e, "back") || (e.key === "Escape" && !typing(e) && !s.showingPage)) { e.preventDefault(); backToPage(); return; }
      if (bound(e, "next")) { e.preventDefault(); step(1); return; }
      if (bound(e, "prev")) { e.preventDefault(); step(-1); return; }
      if (bound(e, "settings")) { e.preventDefault(); present({ kind: "settings" }); return; }
      if (e.ctrlKey && !e.shiftKey && !e.altKey && /^[1-9]$/.test(e.key)) { e.preventDefault(); jump(+e.key); return; }
      if (bound(e, "view") && s.open?.kind === "session") {
        e.preventDefault();
        const x = session(s.open.id);
        if (x && !isWorkAgent(x) && x.policy !== "readonly" && !x.closed) setMode(x.id, isChat(x) ? "terminal" : "chat");
        return;
      }
      if (typing(e)) return;
      if (bound(e, "new_job")) { e.preventDefault(); present({ kind: "newCommission" }); return; }
      if (bound(e, "new")) { e.preventDefault(); present({ kind: "newErrand" }); return; }
      if (bound(e, "help")) { e.preventDefault(); present({ kind: "help" }); return; }
      if (bound(e, "search")) { e.preventDefault(); setState({ showingPage: true, open: null }); setTimeout(() => window.dispatchEvent(new Event("guild:focus-search")), 0); return; }
      if (bound(e, "quick") && s.showingPage) { e.preventDefault(); (document.querySelector(".start-bar .quick-button") as HTMLButtonElement | null)?.click(); }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return (
    <div className="app">
      <Toolbar />
      {!showingPage && <WorkBar />}
      <main className="content"><Content /></main>
      <HintBar />
      <Sheets />
      <Toasts />
    </div>
  );
}
