export function dollars(n: number | null | undefined): string {
  if (n == null || !isFinite(n)) return "";
  return n >= 100 ? `$${Math.round(n)}` : `$${n.toFixed(2)}`;
}

export function tokens(n: number | null | undefined): string {
  const v = n ?? 0;
  if (v >= 1_000_000) return (v / 1_000_000).toFixed(v >= 10_000_000 ? 0 : 1) + "M";
  if (v >= 1_000) return (v / 1_000).toFixed(v >= 10_000 ? 0 : 1) + "k";
  return String(v);
}

/** The time on the right of a row, as Messages shows it: the time today, "Yesterday", the weekday this week, then the date. */
export function relativeTime(ms: number | null | undefined, now = Date.now()): string {
  if (!ms) return "";
  if (now - ms < 60_000 && ms <= now + 60_000) return "Now";
  const d = new Date(ms), n = new Date(now);
  const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();
  if (sameDay(d, n)) return d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const y = new Date(now - 86_400_000);
  if (sameDay(d, y)) return "Yesterday";
  const weekStart = new Date(n.getFullYear(), n.getMonth(), n.getDate() - 6).getTime();
  if (ms >= weekStart && ms < now) return d.toLocaleDateString(undefined, { weekday: "short" });
  if (d.getFullYear() === n.getFullYear()) return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  return d.toLocaleDateString();
}

export function ago(iso: string | undefined, now = Date.now()): string {
  const ms = iso ? Date.parse(iso) : 0;
  if (!ms) return "";
  const s = Math.max(0, Math.round((now - ms) / 1000));
  if (s < 60) return "just now";
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h} h ago`;
  const days = Math.round(h / 24);
  return days === 1 ? "yesterday" : `${days} days ago`;
}

export function plural(n: number, word: string, many = word + "s") {
  return `${n} ${n === 1 ? word : many}`;
}

/** "resets Jan 1" for the month the daemon's report ends. */
export function resetsText(to: string): string {
  const p = to.slice(0, 10).split("-").map(Number);
  if (p.length !== 3 || !(p[1] >= 1 && p[1] <= 12)) return "";
  let month = p[1];
  if (p[2] !== 1) month = (month % 12) + 1;
  return `resets ${["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"][month - 1]} 1`;
}
