// Window colours from the active colour scheme, worked out as the Mac app's AppTheme does: surface is the
// background 6% of the way to the text, the border 20%. "system" (or a scheme without a background)
// follows Windows' light or dark mode with Fluent's neutral colours.

type RGB = [number, number, number];

function hex(s: string | undefined): RGB | null {
  const m = /^#?([0-9a-f]{6})$/i.exec((s ?? "").trim());
  if (!m) return null;
  const n = parseInt(m[1], 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}
const css = (c: RGB) => `rgb(${c.map(Math.round).join(",")})`;
const mix = (a: RGB, b: RGB, t: number): RGB => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
const lum = (c: RGB) => {
  const f = (v: number) => {
    const x = v / 255;
    return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
};
const contrast = (a: RGB, b: RGB) => (Math.max(lum(a), lum(b)) + 0.05) / (Math.min(lum(a), lum(b)) + 0.05);

export interface Scheme { name: string; background?: string; foreground?: string; accent?: string; muted?: string; warning?: string; danger?: string; builtin?: boolean }

export function applyTheme(scheme: Scheme | undefined) {
  const root = document.documentElement;
  const bg = hex(scheme?.background);
  const vars = ["--bg", "--surface", "--surface-2", "--border", "--text", "--muted", "--accent", "--on-accent", "--wait", "--bad", "--good", "--hover"];
  if (!bg) {
    for (const v of vars) root.style.removeProperty(v);
    root.dataset.scheme = "system";
    return;
  }
  const fg = hex(scheme?.foreground) ?? (lum(bg) < 0.4 ? [240, 240, 240] : [26, 26, 26]);
  const accent = hex(scheme?.accent) ?? [0, 95, 184];
  const onAccent: RGB = contrast(accent, [255, 255, 255]) >= contrast(accent, [0, 0, 0]) ? [255, 255, 255] : [0, 0, 0];
  const set = (k: string, v: string) => root.style.setProperty(k, v);
  set("--bg", css(bg));
  set("--surface", css(mix(bg, fg, 0.06)));
  set("--surface-2", css(mix(bg, fg, 0.1)));
  set("--border", css(mix(bg, fg, 0.2)));
  set("--text", css(fg));
  set("--muted", css(hex(scheme?.muted) ?? mix(bg, fg, 0.6)));
  set("--accent", css(accent));
  set("--on-accent", css(onAccent));
  set("--wait", css(hex(scheme?.warning) ?? [212, 140, 20]));
  set("--bad", css(hex(scheme?.danger) ?? [196, 43, 28]));
  set("--hover", css(mix(bg, fg, 0.08)));
  set("--good", lum(bg) < 0.4 ? "rgb(108,203,95)" : "rgb(15,123,15)");
  root.dataset.scheme = lum(bg) < 0.4 ? "dark" : "light";
}
