// The connection to the Guild daemon, through the app's bridge (see ../../bridge).
// In the Wails window the bridge's address and token come from the Go side; in a
// browser (cmd/guild-web) the page is served by the bridge and the token is in the URL.

export type JSONValue = any;

interface Connection {
  base: string;
  token: string;
}

declare global {
  interface Window {
    go?: {
      main?: {
        App?: {
          Connection(): Promise<{ url: string; token: string }>;
          SetTitle(t: string): Promise<void>;
          ChooseFolder(title: string, start: string): Promise<string>;
        };
      };
    };
  }
}

let conn: Promise<Connection> | null = null;

export function connection(): Promise<Connection> {
  if (!conn) {
    conn = (async () => {
      const bound = window.go?.main?.App;
      if (bound) {
        const c = await bound.Connection();
        return { base: c.url, token: c.token };
      }
      const params = new URLSearchParams(location.search);
      const token = params.get("token") ?? sessionStorage.getItem("guild.token") ?? "";
      if (token) sessionStorage.setItem("guild.token", token);
      const base = params.get("bridge") ?? location.origin;
      return { base, token };
    })();
  }
  return conn;
}

export class DaemonError extends Error {
  status: number;
  payload: Record<string, any>;
  constructor(status: number, message: string, payload: Record<string, any> = {}) {
    super(message);
    this.status = status;
    this.payload = payload;
  }
}

export async function call<T = JSONValue>(method: string, path: string, body?: unknown): Promise<T> {
  const c = await connection();
  const res = await fetch(c.base + path, {
    method,
    headers: { "X-Guild-Token": c.token, ...(body !== undefined ? { "Content-Type": "application/json" } : {}) },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  let data: any = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) throw new DaemonError(res.status, data?.error || `HTTP ${res.status}`, data);
  return data as T;
}

export const get = <T = JSONValue>(path: string) => call<T>("GET", path);
export const post = <T = JSONValue>(path: string, body: unknown = {}) => call<T>("POST", path, body);
export const del = <T = JSONValue>(path: string) => call<T>("DELETE", path);
export const patch = <T = JSONValue>(path: string, body: unknown) => call<T>("PATCH", path, body);

export interface DaemonEvent {
  type: string;
  data?: any;
}

/** Follows GET /v1/events, reconnecting after a second when it drops. Returns a stop function. */
export function subscribe(onEvent: (e: DaemonEvent) => void): () => void {
  let stopped = false;
  let source: EventSource | null = null;
  const open = async () => {
    const c = await connection();
    if (stopped) return;
    source = new EventSource(`${c.base}/v1/events?token=${encodeURIComponent(c.token)}`);
    source.onmessage = (m) => {
      try {
        onEvent(JSON.parse(m.data));
      } catch {
        /* a line we cannot read */
      }
    };
    source.onerror = () => {
      source?.close();
      onEvent({ type: "_disconnected" });
      if (!stopped) setTimeout(open, 1000);
    };
  };
  open();
  return () => {
    stopped = true;
    source?.close();
  };
}

/** A terminal attach stream: frames are a type byte and a payload. */
export interface Attachment {
  send(type: "I" | "R", payload: Uint8Array): void;
  close(): void;
}

export async function attach(
  path: string,
  onFrame: (type: string, payload: Uint8Array) => void,
  onClose: (reason: string) => void,
): Promise<Attachment> {
  const c = await connection();
  const ws = new WebSocket(`${c.base.replace(/^http/, "ws")}/attach?path=${encodeURIComponent(path)}&token=${encodeURIComponent(c.token)}`);
  ws.binaryType = "arraybuffer";
  ws.onmessage = (m) => {
    const b = new Uint8Array(m.data as ArrayBuffer);
    if (b.length) onFrame(String.fromCharCode(b[0]), b.subarray(1));
  };
  ws.onclose = (e) => onClose(e.reason);
  return {
    send(type, payload) {
      if (ws.readyState !== WebSocket.OPEN) return;
      const msg = new Uint8Array(payload.length + 1);
      msg[0] = type.charCodeAt(0);
      msg.set(payload, 1);
      ws.send(msg);
    },
    close() {
      ws.close();
    },
  };
}

export function resizePayload(cols: number, rows: number): Uint8Array {
  const b = new Uint8Array(4);
  new DataView(b.buffer).setUint16(0, cols);
  new DataView(b.buffer).setUint16(2, rows);
  return b;
}

/** Shows a desktop notification through the bridge. */
export async function notify(title: string, body: string) {
  const c = await connection();
  const form = new URLSearchParams({ title, body });
  await fetch(`${c.base}/app/notify`, { method: "POST", headers: { "X-Guild-Token": c.token }, body: form }).catch(() => {});
}

/** Opens a web link in the default browser. */
export async function openURL(url: string) {
  const c = await connection();
  await fetch(`${c.base}/app/open`, { method: "POST", headers: { "X-Guild-Token": c.token }, body: new URLSearchParams({ url }) }).catch(() => {});
}

/** Whether the window can show Windows' folder picker (the Wails app can; a browser cannot). */
export const canChooseFolder = () => !!window.go?.main?.App?.ChooseFolder;

/** Opens the folder picker. Resolves to the folder chosen, or "" when cancelled. */
export async function chooseFolder(title: string, start = ""): Promise<string> {
  const app = window.go?.main?.App;
  if (!app?.ChooseFolder) return "";
  return (await app.ChooseFolder(title, start)) ?? "";
}

export function setWindowTitle(title: string) {
  document.title = title;
  window.go?.main?.App?.SetTitle(title).catch(() => {});
}
