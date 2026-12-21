import { ReactNode, useEffect, useRef, useState } from "react";
import { Icon } from "./Icon";
import { RingMark } from "../logic/nav";
import { marked } from "marked";
import DOMPurify from "dompurify";
import { openURL } from "../api/client";

export function Button(props: {
  children?: ReactNode; onClick?: () => void; kind?: "primary" | "secondary" | "subtle" | "link" | "danger"; icon?: string;
  title?: string; disabled?: boolean; small?: boolean; type?: "button" | "submit"; className?: string; ariaLabel?: string;
}) {
  const { kind = "secondary", icon, small } = props;
  return (
    <button type={props.type ?? "button"} className={`btn btn-${kind}${small ? " btn-small" : ""} ${props.className ?? ""}`} onClick={props.onClick}
      title={props.title} disabled={props.disabled} aria-label={props.ariaLabel}>
      {icon && <Icon name={icon} size={small ? 14 : 16} />}
      {props.children && <span>{props.children}</span>}
    </button>
  );
}

export function IconButton(props: { icon: string; title: string; onClick?: () => void; active?: boolean; disabled?: boolean; badge?: number }) {
  return (
    <button type="button" className={"icon-btn" + (props.active ? " active" : "")} onClick={props.onClick} title={props.title} aria-label={props.title} disabled={props.disabled}>
      <Icon name={props.icon} size={18} />
      {props.badge ? <span className="badge">{props.badge > 99 ? "99+" : props.badge}</span> : null}
    </button>
  );
}

export type Tone = "good" | "wait" | "bad" | "quiet" | "accent";

export function Pill({ text, tone = "quiet" }: { text: string; tone?: Tone }) {
  return <span className={`pill tone-${tone}`}>{text}</span>;
}

const ringColor = (c: string) => (c === "accent" ? "var(--accent)" : c === "wait" ? "var(--wait)" : c === "good" ? "var(--good)" : "var(--muted)");

/** The circle of a commission: the icon of its step and a ring (see RequestList.mark in the Mac app). */
export function Ring({ mark, progress, size = 32 }: { mark: RingMark; progress: number | null; size?: number }) {
  const r = size / 2 - 2, c = 2 * Math.PI * r;
  const ring = mark.ring;
  return (
    <span className="ring" style={{ width: size, height: size }}>
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`}>
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--border)" strokeWidth={2.5} />
        {ring.kind === "progress" && progress != null && (
          <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--accent)" strokeWidth={2.5} strokeLinecap="round"
            strokeDasharray={`${c * Math.max(0.04, progress)} ${c}`} transform={`rotate(-90 ${size / 2} ${size / 2})`} />
        )}
        {(ring.kind === "full" || ring.kind === "dashed") && (
          <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke={ringColor(ring.color)} strokeWidth={2.5}
            strokeDasharray={ring.kind === "dashed" ? `${c / 16} ${c / 32}` : undefined} />
        )}
      </svg>
      <span className={"ring-icon" + (mark.dimmed ? " dimmed" : "")}><Icon name={mark.symbol} size={size * 0.5} /></span>
    </span>
  );
}

export function StatusDot({ status, size = 10 }: { status: string; size?: number }) {
  const tone = status === "working" || status === "finished" ? "good" : status === "waiting" ? "wait" : status === "approval" ? "bad" : "quiet";
  return <span className={`status-dot tone-${tone}${status === "working" ? " pulse" : ""}`} style={{ width: size, height: size }} aria-label={status} />;
}

export function NeedsYouDot() {
  return <span className="needs-dot" aria-label="Needs you" title="Needs you" />;
}

export function Spinner({ size = 14 }: { size?: number }) {
  return <span className="spinner" style={{ width: size, height: size }} aria-label="Working" />;
}

/** A modal sheet over the window, as the Mac app's sheets are. Esc closes it. */
export function Sheet({ title, children, onClose, width = 560, footer }: { title: string; children: ReactNode; onClose: () => void; width?: number; footer?: ReactNode }) {
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", h, true);
    return () => window.removeEventListener("keydown", h, true);
  }, [onClose]);
  return (
    <div className="scrim" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="sheet" style={{ width }} role="dialog" aria-modal="true" aria-label={title}>
        <div className="sheet-head">
          <h2>{title}</h2>
          <IconButton icon="x" title="Close" onClick={onClose} />
        </div>
        <div className="sheet-body">{children}</div>
        {footer && <div className="sheet-foot">{footer}</div>}
      </div>
    </div>
  );
}

/** A small panel under a button (the Mac app's popovers). */
export function Popover({ open, onClose, children, align = "left", width }: { open: boolean; onClose: () => void; children: ReactNode; align?: "left" | "right"; width?: number }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const down = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node) && !(e.target as HTMLElement).closest?.(".popover-anchor-" + align)) onClose();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onClose();
      }
    };
    setTimeout(() => window.addEventListener("mousedown", down), 0);
    window.addEventListener("keydown", key, true);
    return () => {
      window.removeEventListener("mousedown", down);
      window.removeEventListener("keydown", key, true);
    };
  }, [open, onClose, align]);
  if (!open) return null;
  return <div ref={ref} className={"popover popover-" + align} style={{ width }}>{children}</div>;
}

export interface MenuItem { label: string; icon?: string; onClick?: () => void; disabled?: boolean; danger?: boolean; checked?: boolean; separator?: boolean; hint?: string }

/** A drop-down menu button. */
export function Menu({ label, icon, items, align = "left", title, kind = "subtle" }: { label?: string; icon?: string; items: MenuItem[]; align?: "left" | "right"; title?: string; kind?: "subtle" | "secondary" }) {
  const [open, setOpen] = useState(false);
  return (
    <span className="menu-wrap">
      <Button kind={kind} icon={icon} onClick={() => setOpen((o) => !o)} title={title} ariaLabel={title ?? label}>
        {label}
        {label && <Icon name="chevron-down" size={12} className="caret" />}
      </Button>
      <Popover open={open} onClose={() => setOpen(false)} align={align}>
        <div className="menu" role="menu">
          {items.map((it, i) =>
            it.separator ? <div key={i} className="menu-sep" /> : (
              <button key={i} role="menuitem" className={"menu-item" + (it.danger ? " danger" : "")} disabled={it.disabled}
                onClick={() => { setOpen(false); it.onClick?.(); }}>
                <span className="menu-check">{it.checked ? <Icon name="check" size={14} /> : it.icon ? <Icon name={it.icon} size={14} /> : null}</span>
                <span className="menu-label">{it.label}</span>
                {it.hint && <span className="menu-hint">{it.hint}</span>}
              </button>
            ),
          )}
        </div>
      </Popover>
    </span>
  );
}

marked.setOptions({ gfm: true, breaks: false });

/** Markdown as the Mac app's MarkdownText draws it; links open in the browser. */
export function Markdown({ text, className }: { text: string; className?: string }) {
  const html = DOMPurify.sanitize(marked.parse(text ?? "", { async: false }) as string);
  return (
    <div className={"md " + (className ?? "")} dangerouslySetInnerHTML={{ __html: html }}
      onClick={(e) => {
        const a = (e.target as HTMLElement).closest("a");
        if (a?.href) {
          e.preventDefault();
          openURL(a.href);
        }
      }} />
  );
}

export function Field({ label, children, hint }: { label: string; children: ReactNode; hint?: string }) {
  return (
    <label className="field">
      <span className="field-label">{label}</span>
      {children}
      {hint && <span className="field-hint">{hint}</span>}
    </label>
  );
}

export function ErrorLine({ text }: { text: string }) {
  return text ? <div className="error-line" role="alert">{text}</div> : null;
}

export function Segmented<T extends string>({ value, options, onChange, ariaLabel }: { value: T; options: { value: T; label: string; count?: number }[]; onChange: (v: T) => void; ariaLabel: string }) {
  return (
    <div className="segmented" role="radiogroup" aria-label={ariaLabel}>
      {options.map((o) => (
        <button key={o.value} role="radio" aria-checked={value === o.value} className={value === o.value ? "on" : ""} onClick={() => onChange(o.value)}>
          {o.label}
          {o.count != null && <span className="seg-count">{o.count}</span>}
        </button>
      ))}
    </div>
  );
}

export function Disclosure({ title, children, defaultOpen = false, right }: { title: ReactNode; children: ReactNode; defaultOpen?: boolean; right?: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section className={"disclosure" + (open ? " open" : "")}>
      <button className="disclosure-head" onClick={() => setOpen(!open)} aria-expanded={open}>
        <Icon name="chevron-right" size={12} className="disclosure-caret" />
        <span className="disclosure-title">{title}</span>
        {right && <span className="disclosure-right">{right}</span>}
      </button>
      {open && <div className="disclosure-body">{children}</div>}
    </section>
  );
}
