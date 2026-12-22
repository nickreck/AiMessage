// The "How involved" rules ported from AgentKit (DialsTests, JobFormInvolvementTests, JobFormMemoryTests).
import { describe, expect, it } from "vitest";
import {
  autonomyExamples, choosePreset, customDials, dialsCaption, effectiveDials, initialChoice, involvementLayout, isCustom,
  loadForm, makeDials, parsePolicy, readDials, resolve, saveForm,
} from "../logic/dials";

const balanced = { discovery: 3, requirements: 3, planner_freedom: 3, plan_detail: 3, supervision: 3, consult_rights: 3, code_review: 5, test_level: 5 };
const policy = parsePolicy({
  default: 5,
  presets: [
    { level: 5, name: "Balanced", policy: { dials: balanced, gates: { approach: { disposition: "inform" }, assumption: { disposition: "inform", if_important: "ask" }, handoff: { disposition: "ask" } } } },
    { level: 1, name: "Free rein", policy: { dials: { ...balanced, discovery: 1 } } },
  ],
  dials: [{ id: "discovery", label: "Discovery", description: "How much it studies", levels: [{ level: 2, label: "Light" }, { level: 1, label: "None" }] }],
});

class MemStore { m = new Map<string, string>(); getItem(k: string) { return this.m.get(k) ?? null; } setItem(k: string, v: string) { this.m.set(k, v); } removeItem(k: string) { this.m.delete(k); } }

describe("dials", () => {
  it("parses the policy in order", () => {
    expect(policy.presets.map((p) => p.level)).toEqual([1, 5]);
    expect(policy.dialDefs[0].positions.map((p) => p.level)).toEqual([1, 2]);
  });
  it("reads only complete dials and clamps", () => {
    expect(readDials({ discovery: 1 })).toBeNull();
    expect(makeDials({ discovery: 9 }).discovery).toBe(5);
    expect(makeDials().supervision).toBe(3);
  });
  it("stores dials only when they differ from the preset", () => {
    expect(customDials(policy, 5, makeDials(balanced))).toBeNull();
    const tuned = makeDials({ ...balanced, discovery: 4 });
    expect(customDials(policy, 5, tuned)).toEqual(tuned);
    expect(isCustom(policy, 5, tuned)).toBe(true);
    expect(dialsCaption(policy, 5, tuned)).toBe("Custom (from Balanced)");
    expect(dialsCaption(policy, 5, null)).toBe("Starting from Balanced");
  });
  it("shows the preset's dials, else the middle", () => {
    expect(effectiveDials(policy, 1, null).discovery).toBe(1);
    expect(effectiveDials(policy, 0, null)).toEqual(makeDials(balanced));
    expect(effectiveDials(parsePolicy({}), 3, null)).toEqual(makeDials());
  });
  it("resolves an unset level to the default", () => {
    expect(resolve(policy, 0)).toBe(5);
    expect(resolve(policy, 7)).toBe(7);
  });
  it("gives engineers the dials and domain experts the choice", () => {
    expect(involvementLayout(true)).toBe("dialsOnly");
    expect(involvementLayout(false)).toBe("presetOrFineTune");
    expect(initialChoice(policy, 5, null)).toBe("preset");
    expect(initialChoice(policy, 5, makeDials({ ...balanced, discovery: 4 }))).toBe("fineTune");
    expect(choosePreset(policy, 0)).toEqual({ level: 5, dials: null });
  });
  it("describes a preset's decisions", () => {
    const rows = autonomyExamples(policy.presets[1].gates);
    expect(rows.map((r) => r.icon)).toEqual(["flag", "flag", "hand"]);
    expect(rows[1].text).toContain("important ones it asks you");
  });
  it("remembers the form", () => {
    const s = new MemStore();
    expect(loadForm(s)).toEqual({ level: null, dials: null, effort: null, budget: null });
    const tuned = makeDials({ ...balanced, discovery: 4 });
    saveForm(s, { level: 7, dials: tuned, effort: "high", budget: "20" });
    expect(loadForm(s)).toEqual({ level: 7, dials: tuned, effort: "high", budget: "20" });
    saveForm(s, { level: 5, dials: null, effort: "", budget: "" });
    expect(loadForm(s).dials).toBeNull();
    s.setItem("commission.dials", "not json");
    expect(loadForm(s).dials).toBeNull();
  });
});
