// Key bindings, in the keymap's own words ("cmd+]", "shift+cmd+e"). On Windows "cmd" means Ctrl, so the
// Mac's defaults carry over and a keymap saved on a Mac still works. Hints are only ever shown through
// tip() and the hint bar, which show nothing to a domain expert (see CLAUDE.md, "One view, two audiences").
import { getState, isEngineer } from "./store";

export const DEFAULT_KEYS: Record<string, string[]> = {
  new: ["n", "cmd+n"],
  new_job: ["shift+cmd+n"],
  quick: ["q"],
  back: ["ctrl+\\"],
  next: ["cmd+]"],
  prev: ["cmd+["],
  view: ["shift+cmd+e"],
  settings: ["cmd+,"],
  help: ["?"],
  search: ["/"],
};

export function keymap(): Record<string, string[]> {
  const custom = getState().settings?.keymap ?? {};
  const map = { ...DEFAULT_KEYS };
  for (const [k, v] of Object.entries(custom)) {
    const list = (Array.isArray(v) ? v : [v]).filter((x) => typeof x === "string" && x);
    if (list.length) map[k] = list as string[];
  }
  return map;
}

/** "shift+cmd+e" as Windows writes it: "Ctrl+Shift+E". */
export function label(binding: string): string {
  const parts = binding.toLowerCase().split("+");
  const key = parts.pop() ?? "";
  const mods = new Set(parts.map((m) => (m === "cmd" || m === "command" || m === "ctrl" || m === "control" ? "ctrl" : m === "option" || m === "opt" ? "alt" : m)));
  const order = ["ctrl", "alt", "shift"].filter((m) => mods.has(m)).map((m) => m[0].toUpperCase() + m.slice(1));
  const k = key === "\\" ? "\\" : key.length === 1 ? key.toUpperCase() : key[0].toUpperCase() + key.slice(1);
  return [...order, k].join("+");
}

export function keyLabel(action: string): string {
  const b = keymap()[action]?.[0];
  return b ? label(b) : "";
}

/** A tooltip: the name, with its key for an engineer. */
export function tip(name: string, action?: string): string {
  if (!action || !isEngineer()) return name;
  const k = keyLabel(action);
  return k ? `${name} (${k})` : name;
}

export function matches(e: KeyboardEvent, binding: string): boolean {
  const parts = binding.toLowerCase().split("+");
  const key = parts.pop() ?? "";
  const ctrl = parts.some((m) => ["cmd", "command", "ctrl", "control"].includes(m));
  const shift = parts.includes("shift");
  const alt = parts.some((m) => ["alt", "option", "opt"].includes(m));
  if (e.ctrlKey !== ctrl || e.altKey !== alt) return false;
  const k = e.key.toLowerCase();
  if (key.length === 1 && !/[a-z0-9]/.test(key)) {
    // Punctuation: shift is part of the character ("?" is shift+/), so only compare the character.
    return k === key || (key === "\\" && e.code === "Backslash") || (key === "]" && e.code === "BracketRight") || (key === "[" && e.code === "BracketLeft");
  }
  return e.shiftKey === shift && k === key;
}

export function bound(e: KeyboardEvent, action: string): boolean {
  return (keymap()[action] ?? []).some((b) => matches(e, b));
}

export const typing = (e: KeyboardEvent) => {
  const t = e.target as HTMLElement | null;
  return !!t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable || !!t.closest(".xterm"));
};
