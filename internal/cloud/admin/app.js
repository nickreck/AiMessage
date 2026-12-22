"use strict";

// The Guild usage dashboard. It signs in with GitHub's device flow through the service's relays,
// keeps the token in this tab's sessionStorage, and reads the admin routes with it. Every value
// from the service reaches the page through textContent or an SVG attribute, never as markup.

const TOKEN_KEY = "guild-admin-token";
const REFRESH_MS = 30_000;
const DEFAULT_POLL_S = 5;
const SLOW_DOWN_S = 5;
const MAX_VERSION_BARS = 10;
const MAX_LABEL_CHARS = 16;
const SVG_NS = "http://www.w3.org/2000/svg";

const $ = (id) => document.getElementById(id);

class APIError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

async function api(method, path, { token, body } = {}) {
  const headers = {};
  if (token) headers.Authorization = "Bearer " + token;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let resp;
  try {
    resp = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      cache: "no-store",
      credentials: "omit",
    });
  } catch {
    throw new APIError(0, "The Guild cloud can't be reached.");
  }
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) throw new APIError(resp.status, data.error || resp.statusText);
  return data;
}

function showNotice(text, { retry = false } = {}) {
  $("notice").hidden = !text;
  $("notice-text").textContent = text;
  $("notice-retry").hidden = !retry;
}

function showView(view) {
  $("signin").hidden = view !== "signin";
  $("dashboard").hidden = view !== "dashboard";
  $("sign-out").hidden = view === "signin";
  if (view !== "dashboard") $("updated").textContent = "";
}

function failureText(err) {
  if (err.status === 0 || err.status === 503) {
    return "GitHub or the Guild cloud can't be reached right now. Try again in a minute.";
  }
  return err.message || "Something went wrong.";
}

const SIGN_IN_ENDED = {
  expired: "The code expired before it was entered. Start again to get a new one.",
  denied: "The sign-in was refused on GitHub. Start again to try once more.",
};

let signIn = null;

// viewGeneration changes whenever the page leaves the dashboard for sign-in, so a refresh that
// was still loading knows not to show it again.
let viewGeneration = 0;

function showSignIn(message = "") {
  viewGeneration++;
  stopSignIn();
  stopRefresh();
  showView("signin");
  showNotice(message);
  $("code").hidden = true;
  $("start").hidden = false;
  $("start").textContent = message ? "Start again" : "Sign in with GitHub";
}

function stopSignIn() {
  if (signIn) clearTimeout(signIn.timer);
  signIn = null;
}

function httpsLink(uri) {
  try {
    const url = new URL(uri);
    return url.protocol === "https:" ? url.href : "";
  } catch {
    return "";
  }
}

function showCode(flow) {
  $("user-code").textContent = flow.user_code;
  const verify = $("verify");
  const href = httpsLink(flow.verification_uri);
  if (href) verify.href = href;
  else verify.removeAttribute("href");
  verify.textContent = href ? "Open GitHub to enter the code" : flow.verification_uri;
  $("code").hidden = false;
  $("start").hidden = true;
}

async function startSignIn() {
  stopSignIn();
  showNotice("");
  $("start").disabled = true;
  try {
    const flow = await api("POST", "/v1/admin/signin");
    showCode(flow);
    signIn = {
      deviceCode: flow.device_code,
      interval: flow.interval || DEFAULT_POLL_S,
      deadline: Date.now() + flow.expires_in * 1000,
    };
    schedulePoll(signIn);
  } catch (err) {
    showSignIn(failureText(err));
  } finally {
    $("start").disabled = false;
  }
}

function schedulePoll(flow) {
  flow.timer = setTimeout(() => poll(flow), flow.interval * 1000);
}

async function poll(flow) {
  if (Date.now() > flow.deadline) return showSignIn(SIGN_IN_ENDED.expired);
  let state;
  try {
    state = await api("POST", "/v1/admin/signin/poll", { body: { device_code: flow.deviceCode } });
  } catch (err) {
    if (signIn !== flow) return;
    if (err.status === 0 || err.status === 503) {
      showNotice(failureText(err));
      return schedulePoll(flow);
    }
    return showSignIn(failureText(err));
  }
  if (signIn !== flow) return;
  showNotice("");
  if (state.status === "signed_in") {
    stopSignIn();
    sessionStorage.setItem(TOKEN_KEY, state.access_token);
    return refresh();
  }
  if (SIGN_IN_ENDED[state.status]) return showSignIn(SIGN_IN_ENDED[state.status]);
  if (state.status === "slow_down") flow.interval = state.interval || flow.interval + SLOW_DOWN_S;
  schedulePoll(flow);
}

function signOut() {
  sessionStorage.removeItem(TOKEN_KEY);
  showSignIn();
}

let refreshTimer = 0;

function stopRefresh() {
  clearTimeout(refreshTimer);
  refreshTimer = 0;
}

function scheduleRefresh() {
  stopRefresh();
  if (document.visibilityState === "visible") refreshTimer = setTimeout(refresh, REFRESH_MS);
}

async function refresh() {
  stopRefresh();
  const token = sessionStorage.getItem(TOKEN_KEY);
  if (!token) return showSignIn();
  const generation = viewGeneration;
  $("dashboard").classList.add("loading");
  try {
    const [summary, users] = await Promise.all([
      api("GET", "/v1/admin/summary", { token }),
      api("GET", "/v1/admin/users", { token }),
    ]);
    if (generation !== viewGeneration) return;
    showNotice("");
    showView("dashboard");
    renderDashboard(summary, users);
    scheduleRefresh();
  } catch (err) {
    if (generation !== viewGeneration) return;
    if (err.status === 401) {
      sessionStorage.removeItem(TOKEN_KEY);
      return showSignIn("Your GitHub sign-in has ended. Sign in again to go on.");
    }
    if (err.status === 403) {
      showView("message");
      showNotice(`This GitHub account can't see the statistics: ${err.message}. ` +
        "Sign out to use another account.");
    } else {
      if ($("dashboard").hidden) showView("message");
      showNotice(failureText(err), { retry: true });
    }
    scheduleRefresh();
  } finally {
    $("dashboard").classList.remove("loading");
  }
}

function onVisibilityChange() {
  if (document.visibilityState !== "visible") return stopRefresh();
  if (sessionStorage.getItem(TOKEN_KEY)) refresh();
}

const integer = new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 });
const dollars = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD" });

function fmtInt(n) {
  return integer.format(n);
}

function fmtMicros(micros) {
  return dollars.format(micros / 1e6);
}

function plural(n, one, many) {
  return fmtInt(n) + " " + (n === 1 ? one : many);
}

function fmtMonth(month) {
  const [year, mon] = month.split("-").map(Number);
  return new Date(Date.UTC(year, mon - 1, 1)).toLocaleDateString(undefined,
    { month: "long", year: "numeric", timeZone: "UTC" });
}

function fmtDay(day) {
  return new Date(day + "T00:00:00Z").toLocaleDateString(undefined,
    { month: "short", day: "numeric", timeZone: "UTC" });
}

function fmtTime(at) {
  return new Date(at).toLocaleString(undefined,
    { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

function spendPeriod(costMonth) {
  return "estimated, " + fmtMonth(costMonth.month) + " (UTC)";
}

const AUDIENCES = { engineer: "Engineer", domain_expert: "Domain expert" };

function audienceName(audience) {
  return AUDIENCES[audience] || audience || "Not set";
}

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function svg(tag, attrs, text) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [name, value] of Object.entries(attrs)) node.setAttribute(name, String(value));
  if (text !== undefined) node.textContent = text;
  return node;
}

function titled(node, title) {
  node.append(svg("title", {}, title));
  return node;
}

// table builds a table of rows; each column has a heading, a cell(row) text and whether it holds
// numbers (right-aligned, tabular figures).
function table(columns, rows, empty = "No reports yet.") {
  if (rows.length === 0) return el("p", "muted", empty);
  const t = el("table");
  const head = t.createTHead().insertRow();
  for (const col of columns) {
    const th = el("th", col.numeric ? "num" : "", col.heading);
    th.scope = "col";
    head.append(th);
  }
  const body = t.createTBody();
  for (const row of rows) {
    const tr = body.insertRow();
    for (const col of columns) tr.append(el("td", col.numeric ? "num" : "", col.cell(row)));
  }
  return t;
}

function tile(label, value, note) {
  const node = el("div", "tile");
  node.append(el("div", "tile-label", label), el("div", "tile-value", value),
    el("div", "tile-note", note));
  return node;
}

function renderTiles(s) {
  $("tiles").replaceChildren(
    tile("Live now", fmtInt(s.live_users),
      plural(s.live_machines, "machine", "machines") + ", last 10 minutes"),
    tile("Users (ever)", fmtInt(s.users), "every account that reported"),
    tile("Active 7 days", fmtInt(s.active_7d), "users, last 7 days"),
    tile("Active 30 days", fmtInt(s.active_30d), "users, last 30 days"),
    tile("Machines (ever)", fmtInt(s.machines), "every machine that reported"),
    tile("Projects", fmtInt(s.projects), fmtInt(s.synced_projects) + " synced, machines seen in 30 days"),
    tile("Spend this month", fmtMicros(s.cost_month.micros), spendPeriod(s.cost_month)),
  );
}

const CHART_W = 560;

// barPath is a bar from (x, y) to the right, w long and h thick: rounded at its data end,
// square at the baseline.
function barPath(x, y, w, h) {
  const r = Math.min(4, w / 2, h / 2);
  return `M${x} ${y}H${x + w - r}Q${x + w} ${y} ${x + w} ${y + r}V${y + h - r}` +
    `Q${x + w} ${y + h} ${x + w - r} ${y + h}H${x}Z`;
}

// columnPath is a column standing on the baseline at y, w wide and h tall: rounded at its top.
function columnPath(x, y, w, h) {
  const r = Math.min(4, w / 2, h);
  return `M${x} ${y}V${y - h + r}Q${x} ${y - h} ${x + r} ${y - h}H${x + w - r}` +
    `Q${x + w} ${y - h} ${x + w} ${y - h + r}V${y}Z`;
}

// versionsWithOther keeps at most max versions, folding the smallest into one "Other".
function shortLabel(text) {
  return text.length > MAX_LABEL_CHARS ? text.slice(0, MAX_LABEL_CHARS - 1) + "…" : text;
}

function versionsWithOther(versions, max) {
  if (versions.length <= max) return versions;
  const rest = versions.slice(max - 1).reduce((n, v) => n + v.machines, 0);
  return [...versions.slice(0, max - 1), { version: "Other", machines: rest }];
}

function versionsChart(versions) {
  if (versions.length === 0) return el("p", "muted", "No reports in the last 30 days.");
  const rows = versionsWithOther(versions, MAX_VERSION_BARS);
  const rowH = 28, barH = 16, labelW = 120, valueW = 48;
  const plotW = CHART_W - labelW - valueW;
  const max = Math.max(...rows.map((v) => v.machines), 1);
  const height = rows.length * rowH;
  const chart = svg("svg", { viewBox: `0 0 ${CHART_W} ${height}`, role: "img",
    "aria-label": "Machines per app version" });
  chart.append(svg("line", { class: "axis", x1: labelW, x2: labelW, y1: 0, y2: height }));
  rows.forEach((v, i) => {
    const y = i * rowH;
    const w = (v.machines / max) * plotW;
    const name = v.version || "Unknown";
    const row = titled(svg("g", { class: "mark" }), `${name}: ${plural(v.machines, "machine", "machines")}`);
    row.append(
      svg("rect", { class: "hit", x: 0, y, width: CHART_W, height: rowH }),
      svg("text", { class: "label", x: labelW - 8, y: y + rowH / 2, "text-anchor": "end" }, shortLabel(name)),
    );
    const barY = y + (rowH - barH) / 2;
    if (w > 0) row.append(svg("path", { class: "bar", d: barPath(labelW, barY, w, barH) }));
    row.append(svg("text", { class: "value", x: labelW + w + 6, y: y + rowH / 2 }, fmtInt(v.machines)));
    chart.append(row);
  });
  return chart;
}

// niceStep is a round tick step (1, 2 or 5 times a power of ten) that splits max into about
// four parts.
function niceStep(max) {
  const raw = Math.max(max, 1) / 4;
  const power = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 5, 10].map((m) => m * power).find((s) => s >= raw);
  return Math.max(1, step);
}

function dailyChart(days) {
  const height = 200, left = 40, bottom = 24, top = 16;
  const plotW = CHART_W - left, plotH = height - bottom - top;
  const baseY = height - bottom;
  const peak = Math.max(...days.map((d) => d.users), 0);
  const step = niceStep(peak);
  const max = Math.max(step, Math.ceil(peak / step) * step);
  const slot = plotW / Math.max(days.length, 1);
  const colW = Math.min(24, slot - 2);
  const chart = svg("svg", { viewBox: `0 0 ${CHART_W} ${height}`, role: "img",
    "aria-label": "Users active each day over the last 30 days" });
  for (let tick = 0; tick <= max; tick += step) {
    const y = baseY - (tick / max) * plotH;
    chart.append(
      svg("line", { class: tick === 0 ? "axis" : "gridline", x1: left, x2: CHART_W, y1: y, y2: y }),
      svg("text", { class: "tick", x: left - 6, y, "text-anchor": "end" }, fmtInt(tick)),
    );
  }
  days.forEach((d, i) => {
    const x = left + i * slot;
    const h = (d.users / max) * plotH;
    const col = titled(svg("g", { class: "mark" }), `${fmtDay(d.day)}: ${plural(d.users, "user", "users")}`);
    col.append(svg("rect", { class: "hit", x, y: top, width: slot, height: plotH }));
    const colX = x + (slot - colW) / 2;
    if (h > 0) col.append(svg("path", { class: "bar", d: columnPath(colX, baseY, colW, h) }));
    chart.append(col);
    const fromEnd = days.length - 1 - i;
    if (fromEnd % 7 === 0) {
      const anchor = fromEnd === 0
        ? { x: x + slot, "text-anchor": "end" }
        : { x: x + slot / 2, "text-anchor": "middle" };
      chart.append(svg("text", { class: "tick", y: baseY + 16, ...anchor }, fmtDay(d.day)));
    }
  });
  const last = days[days.length - 1];
  if (last) {
    const y = baseY - (last.users / max) * plotH - 6;
    const x = left + (days.length - 0.5) * slot;
    chart.append(svg("text", { class: "value", x, y, "text-anchor": "middle" }, fmtInt(last.users)));
  }
  return chart;
}

function renderDashboard(s, users) {
  $("updated").textContent = "Updated " + fmtTime(s.as_of);
  renderTiles(s);
  $("versions-chart").replaceChildren(versionsChart(s.versions));
  $("daily-chart").replaceChildren(dailyChart(s.daily_active));
  $("daily-table").replaceChildren(table([
    { heading: "Day (UTC)", cell: (d) => fmtDay(d.day) },
    { heading: "Users", cell: (d) => fmtInt(d.users), numeric: true },
  ], s.daily_active));
  $("agents").replaceChildren(table([
    { heading: "Agent", cell: (a) => a.agent },
    { heading: "Machines", cell: (a) => fmtInt(a.machines), numeric: true },
  ], s.agents));
  $("audiences").replaceChildren(table([
    { heading: "Audience", cell: (a) => audienceName(a.audience) },
    { heading: "Machines", cell: (a) => fmtInt(a.machines), numeric: true },
  ], s.audiences));
  $("spend-month").textContent = spendPeriod(s.cost_month);
  const byTool = Object.entries(s.cost_month.by_tool || {}).sort((a, b) => b[1] - a[1]);
  $("spend").replaceChildren(table([
    { heading: "Agent", cell: ([tool]) => tool },
    { heading: "Spend", cell: ([, micros]) => fmtMicros(micros), numeric: true },
  ], byTool, "No spend reported this month."));
  $("users").replaceChildren(table([
    { heading: "GitHub login", cell: (u) => u.login },
    { heading: "Machines", cell: (u) => fmtInt(u.machines), numeric: true },
    { heading: "Version", cell: (u) => u.app_version || "Unknown" },
    { heading: "Last seen", cell: (u) => fmtTime(u.last_seen) },
    { heading: "Projects", cell: (u) => fmtInt(u.projects), numeric: true },
    { heading: "Spend this month", cell: (u) => fmtMicros(u.cost_month_micros), numeric: true },
  ], users));
}

$("start").addEventListener("click", startSignIn);
$("sign-out").addEventListener("click", signOut);
$("notice-retry").addEventListener("click", refresh);
document.addEventListener("visibilitychange", onVisibilityChange);
refresh();
