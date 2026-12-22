// "How involved" on the New commission form, as the Mac app's JobFormInvolvementControl and PolicyDials draw it.
// An engineer gets the six dials directly. A domain expert picks Preset (a named menu, with what it means) or
// Fine-tune (the dials only). The rules are in logic/dials.ts.
import { KeyboardEvent, useEffect, useRef, useState } from "react";
import { Icon } from "./Icon";
import { Button, Segmented } from "./ui";
import {
  autonomyExamples, autonomySummary, choosePreset, clampDial, DialDef, Dials, dialsCaption, DIAL_MAX, DIAL_MIN, customDials,
  effectiveDials, initialChoice, involvementLayout, InvolvementChoice, isCustom, LEVEL_MAX, LEVEL_MIN, PolicySet, preset, presetName, resolve,
} from "../logic/dials";

export function InvolvementControl({ policy, level, dials, engineer, onChange }: {
  policy: PolicySet; level: number; dials: Dials | null; engineer: boolean; onChange: (level: number, dials: Dials | null) => void;
}) {
  const [choice, setChoice] = useState<InvolvementChoice>("preset");
  const custom = isCustom(policy, level, dials);
  // The dials can arrive after the form (the policy loads with it), so react as well as open on the restored state.
  const opened = useRef(false);
  useEffect(() => {
    if (!opened.current && policy.presets.length) { opened.current = true; setChoice(initialChoice(policy, level, dials)); }
  }, [policy]);
  useEffect(() => { if (custom) setChoice("fineTune"); }, [custom]);
  const apply = (s: { level: number; dials: Dials | null }) => onChange(s.level, s.dials);

  const dialsSection = policy.dialDefs.length > 0 && (
    <div className="involvement">
      <div className="row spread">
        <span className="muted small">{dialsCaption(policy, level, dials)}</span>
        {custom && <Button kind="link" small title="Go back to the preset" onClick={() => apply(choosePreset(policy, level))}>Reset</Button>}
      </div>
      {policy.dialDefs.map((d) => {
        const values = effectiveDials(policy, level, dials);
        return <DialRow key={d.id} dial={d} value={values[d.id]}
          onChange={(v) => onChange(level, customDials(policy, resolve(policy, level), { ...values, [d.id]: v }))} />;
      })}
    </div>
  );

  if (involvementLayout(engineer) === "dialsOnly") return dialsSection || null;
  const shown = resolve(policy, level);
  return (
    <div className="involvement">
      <Segmented ariaLabel="How involved" value={choice} options={[{ value: "preset", label: "Preset" }, { value: "fineTune", label: "Fine-tune" }]}
        onChange={(c) => { if (c === "preset") apply(choosePreset(policy, level)); setChoice(c); }} />
      {choice === "preset" ? (
        <div className="involvement">
          <div className="row spread">
            <span className="field-label">Preset</span>
            <select aria-label="Preset" value={shown} onChange={(e) => apply(choosePreset(policy, +e.target.value))}>
              {Array.from({ length: LEVEL_MAX - LEVEL_MIN + 1 }, (_, i) => i + LEVEL_MIN).map((l) => <option key={l} value={l}>{presetName(policy, l)}</option>)}
            </select>
          </div>
          <div>{autonomySummary(shown)}</div>
          <ul className="examples">
            {autonomyExamples(preset(policy, shown)?.gates ?? {}).map((row, i) => (
              <li key={i} className="muted small"><Icon name={row.icon} size={14} /><span>{row.text}</span></li>
            ))}
          </ul>
        </div>
      ) : dialsSection}
    </div>
  );
}

/** One dial: its label and current position on the first line, a five-position slider, and the position's sentence under it. */
function DialRow({ dial, value, onChange }: { dial: DialDef; value: number; onChange: (v: number) => void }) {
  const pos = dial.positions.find((p) => p.level === value);
  // As on the Mac, h and l move the dial as well as the arrow keys.
  const key = (e: KeyboardEvent<HTMLInputElement>) => {
    const delta = e.key === "h" ? -1 : e.key === "l" ? 1 : 0;
    if (!delta) return;
    e.preventDefault();
    const next = clampDial(value + delta);
    if (next !== value) onChange(next);
  };
  const fill = ((value - DIAL_MIN) / (DIAL_MAX - DIAL_MIN)) * 100;
  return (
    <div className="dial" title={dial.description}>
      <div className="row spread">
        <span className="dial-label">{dial.label}</span>
        <span className="muted small">{pos?.label ?? ""}</span>
      </div>
      <div className="dial-track">
        <div className="dial-ticks" aria-hidden="true">
          {Array.from({ length: DIAL_MAX - DIAL_MIN + 1 }, (_, i) => i + DIAL_MIN).map((p) => <span key={p} className={p <= value ? "on" : ""} />)}
        </div>
        <input type="range" min={DIAL_MIN} max={DIAL_MAX} step={1} value={value} onKeyDown={key} style={{ ["--fill" as any]: fill + "%" }}
          onChange={(e) => onChange(clampDial(+e.target.value))} aria-label={dial.label}
          aria-valuetext={`${value} of ${DIAL_MAX}, ${pos?.label ?? ""}`} />
      </div>
      <span className="muted small">{pos?.description ?? ""}</span>
    </div>
  );
}
