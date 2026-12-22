// Ported from AgentKit/Dials.swift, JobFormInvolvement.swift, AutonomyExamples.swift and JobFormMemory.swift: the
// presets and fine-tuning dials of "How involved", as pure rules the New commission form calls.

export const LEVEL_MIN = 1, LEVEL_MAX = 9;
export const DIAL_MIN = 1, DIAL_MAX = 5, DIAL_MIDDLE = 3;
/** The eight dials a job stores. Code review and test level are always at the strictest; the daemon offers the other six. */
export const DIAL_IDS = ["discovery", "requirements", "planner_freedom", "plan_detail", "supervision", "consult_rights", "code_review", "test_level"];

export type Dials = Record<string, number>;
export type Disposition = "decide" | "inform" | "ask";
export interface Gate { disposition: Disposition; ifImportant?: Disposition }
export interface DialPosition { level: number; label: string; description: string }
export interface DialDef { id: string; label: string; description: string; positions: DialPosition[] }
export interface Preset { level: number; name: string; dials: Dials | null; gates: Record<string, Gate> }
export interface PolicySet { presets: Preset[]; defaultLevel: number; dialDefs: DialDef[] }

const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), hi);
export const clampLevel = (l: number) => clamp(l, LEVEL_MIN, LEVEL_MAX);
export const clampDial = (v: number) => clamp(v, DIAL_MIN, DIAL_MAX);
const isDisposition = (s: any): s is Disposition => s === "decide" || s === "inform" || s === "ask";

/** All eight dials, each clamped; a missing one is the middle. */
export function makeDials(values: Record<string, any> = {}): Dials {
  return Object.fromEntries(DIAL_IDS.map((id) => [id, clampDial(typeof values[id] === "number" ? values[id] : DIAL_MIDDLE)]));
}

/** A dials object from the daemon or storage; null unless all eight are numbers. */
export function readDials(j: any): Dials | null {
  if (!j || typeof j !== "object") return null;
  return DIAL_IDS.every((id) => typeof j[id] === "number") ? makeDials(j) : null;
}

export const sameDials = (a: Dials | null, b: Dials | null) => !!a && !!b && DIAL_IDS.every((id) => a[id] === b[id]);

/** GET /v1/work/policy. */
export function parsePolicy(j: any): PolicySet {
  const presets: Preset[] = (j?.presets ?? []).filter((p: any) => (p?.level ?? 0) > 0).map((p: any) => ({
    level: p.level, name: p.name ?? "", dials: readDials(p.policy?.dials),
    gates: Object.fromEntries(Object.entries(p.policy?.gates ?? {}).filter(([, g]: [string, any]) => isDisposition(g?.disposition))
      .map(([k, g]: [string, any]) => [k, { disposition: g.disposition, ifImportant: isDisposition(g.if_important) ? g.if_important : undefined }])),
  })).sort((a: Preset, b: Preset) => a.level - b.level);
  const dialDefs: DialDef[] = (j?.dials ?? []).filter((d: any) => d?.id).map((d: any) => ({
    id: d.id, label: d.label ?? "", description: d.description ?? "",
    positions: (d.levels ?? []).map((l: any) => ({ level: l.level ?? 0, label: l.label ?? "", description: l.description ?? "" }))
      .sort((a: DialPosition, b: DialPosition) => a.level - b.level),
  }));
  return { presets, defaultLevel: clampLevel(j?.default ?? 5), dialDefs };
}

export const emptyPolicy: PolicySet = { presets: [], defaultLevel: 5, dialDefs: [] };

const NAMES = ["Free rein", "Hands off", "Light touch", "Plan check", "Balanced", "Careful", "Close", "Very close", "Strict"];
/** A level out of range (0 means unset) falls back to the default. */
export const resolve = (p: PolicySet, level: number) => (level >= LEVEL_MIN && level <= LEVEL_MAX ? level : p.defaultLevel);
export const preset = (p: PolicySet, level: number) => p.presets.find((x) => x.level === level);
export const presetName = (p: PolicySet, level: number) => preset(p, level)?.name || NAMES[clampLevel(level) - 1];
export const presetDials = (p: PolicySet, level: number) => preset(p, level)?.dials ?? null;

/** The dials to send with a level: null when they match the preset (so the preset applies as it is). */
export function customDials(p: PolicySet, level: number, dials: Dials | null): Dials | null {
  const base = presetDials(p, level);
  if (!dials || !base || sameDials(dials, base)) return null;
  return dials;
}
export const isCustom = (p: PolicySet, level: number, dials: Dials | null) => customDials(p, level, dials) !== null;

/** The dials in force: the job's own, else the preset's, else the middle before the presets load. */
export const effectiveDials = (p: PolicySet, level: number, dials: Dials | null): Dials => dials ?? presetDials(p, resolve(p, level)) ?? makeDials();

/** "Custom (from Balanced)" once the dials differ, else "Starting from Balanced". */
export const dialsCaption = (p: PolicySet, level: number, dials: Dials | null) =>
  isCustom(p, level, dials) ? `Custom (from ${presetName(p, level)})` : `Starting from ${presetName(p, level)}`;

/** Engineers see the dials only; domain experts pick a preset or fine-tune. */
export type InvolvementLayout = "dialsOnly" | "presetOrFineTune";
export const involvementLayout = (engineer: boolean): InvolvementLayout => (engineer ? "dialsOnly" : "presetOrFineTune");
export type InvolvementChoice = "preset" | "fineTune";
/** A domain expert's form opens on Fine-tune only when the restored dials are custom. */
export const initialChoice = (p: PolicySet, level: number, dials: Dials | null): InvolvementChoice =>
  isCustom(p, resolve(p, level), dials) ? "fineTune" : "preset";
/** Choosing a preset, switching back to Preset or Reset: the preset applies as it is. */
export const choosePreset = (p: PolicySet, level: number) => ({ level: resolve(p, level), dials: null as Dials | null });

/** One plain sentence for each of the nine presets. */
export function autonomySummary(level: number): string {
  return [
    "Gets on with it. You hear from it only when it is stuck or wants to change what you asked for.",
    "Works on its own and tells you when the plan is ready. It asks before changing what you asked for.",
    "Makes the usual calls itself and tells you about them. It asks before changing what you asked for.",
    "Makes small calls itself and tells you about them, but waits for your approval before building starts.",
    "Handles small decisions and tells you. It asks you about important assumptions and waits for your approval of the plan.",
    "Asks you about every assumption and waits for your approval of the plan. It still picks how to build things and tells you.",
    "Checks with you before each decision, from how to build it to what the plan says.",
    "Checks every decision with you and has you sign off the finish line before building starts.",
    "Checks everything with you: you confirm its assumptions, sign off the plan and the finish line, and hear from it at every milestone.",
  ][clampLevel(level) - 1];
}

const EXAMPLE_CLASSES = ["approach", "assumption", "handoff", "plan_revision", "scope", "risky"];
const pick = (g: Gate, decide: string, inform: string, ask: string) => ({ decide, inform, ask })[g.disposition];

function exampleLine(cls: string, g: Gate): string {
  switch (cls) {
    case "approach": return "Two ways to build it: " + pick(g, "it picks one and carries on", "it picks one and tells you which", "it asks you which");
    case "assumption":
      if (g.ifImportant && g.ifImportant !== g.disposition) return "Something you did not say: small ones it decides and tells you; important ones it asks you";
      return "Something you did not say: " + pick(g, "it assumes and carries on", "it assumes and tells you", "it asks you first");
    case "handoff": return "The plan is ready: " + pick(g, "building starts right away", "building starts right away and you are told", "it waits for your approval");
    case "plan_revision": return "The plan needs a change while building: " + pick(g, "it changes it and carries on", "it changes it and tells you", "it asks you first");
    case "scope": return "It thinks the commission should change: " + pick(g, "it changes course and carries on", "it changes course and tells you", "it asks you first");
    default: return "Something risky or hard to undo, like deleting data or spending money: it asks you first";
  }
}

function effectiveDisposition(cls: string, g: Gate): Disposition {
  if (cls === "risky") return "ask";
  if (g.ifImportant && g.ifImportant !== g.disposition) return "inform";
  return g.disposition;
}

/** One (icon, line) per kind of decision in the preset's gates; empty before the presets load. */
export function autonomyExamples(gates: Record<string, Gate>): { icon: string; text: string }[] {
  const icons: Record<Disposition, string> = { decide: "check-circle", inform: "flag", ask: "hand" };
  return EXAMPLE_CLASSES.filter((c) => gates[c]).map((c) => ({ icon: icons[effectiveDisposition(c, gates[c])], text: exampleLine(c, gates[c]) }));
}

/** What the New commission form remembers between launches (JobFormMemory): how involved, the dials, the master's care and the budget. */
export const FORM_KEYS = { level: "commission.level", dials: "commission.dials", effort: "commission.effort", budget: "commission.budget" };

export interface SavedForm { level: number | null; dials: Dials | null; effort: string | null; budget: string | null }

export function loadForm(s: Pick<Storage, "getItem">): SavedForm {
  const n = Number(s.getItem(FORM_KEYS.level));
  let dials: Dials | null = null;
  try { dials = readDials(JSON.parse(s.getItem(FORM_KEYS.dials) ?? "null")); } catch { dials = null; }
  return { level: Number.isInteger(n) && n > 0 ? n : null, dials, effort: s.getItem(FORM_KEYS.effort), budget: s.getItem(FORM_KEYS.budget) };
}

export function saveForm(s: Pick<Storage, "setItem" | "removeItem">, f: { level: number; dials: Dials | null; effort: string; budget: string }) {
  s.setItem(FORM_KEYS.level, String(f.level));
  if (f.dials) s.setItem(FORM_KEYS.dials, JSON.stringify(f.dials)); else s.removeItem(FORM_KEYS.dials);
  s.setItem(FORM_KEYS.effort, f.effort);
  s.setItem(FORM_KEYS.budget, f.budget);
}
