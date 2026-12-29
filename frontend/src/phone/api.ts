// The phone app's calls to the phone server (GUI-052, internal/remote). Posts carry
// the app's header, which a page elsewhere cannot send. The phone's key is kept in this
// page's own storage and sent as a header on every call, streams included, and never
// as a cookie, which the browser would send to every port of the same host (SEC-020).
import type { TranscriptEvent } from "../transcript.ts";
import { parseSSE, reconnectDelay, retryAfter, whileShown, type PairAnswer, type PhoneOption, type Shown, type SSEMessage } from "./phone.ts";
import { assertion, creationOptions, registration, requestOptions, type Challenge, type MadeCredential, type Need, type ShownCredential } from "./passkey.ts";

const KEY = "freeloop.phone.key";

function authHeaders(): Record<string, string> {
  const key = localStorage.getItem(KEY);
  return key ? { Authorization: `Bearer ${key}` } : {};
}

export class Unpaired extends Error {}

// PasskeyNeeded is the server refusing an answer or a message until the phone makes its
// passkey or shows it again (OQ-052); need says which.
export class PasskeyNeeded extends Error {
  need: Exclude<Need, "">;
  constructor(need: Exclude<Need, "">, message: string) {
    super(message);
    this.need = need;
  }
}

// SlowDown is the server looking at no pairing code for a while after wrong ones
// (SEC-020); seconds is how long.
export class SlowDown extends Error {
  seconds: number;
  constructor(seconds: number) {
    super("wrong codes were sent just now");
    this.seconds = seconds;
  }
}

export interface PhoneSession {
  id: string;
  title: string;
  status: string;
  projectName: string;
}

export interface PhoneRequest {
  requestId: string;
  sessionId: string;
  toolCallId: string;
  tool: string;
  kind?: string;
  title?: string;
  command?: string;
  paths?: string[];
  // The call's arguments, an edit's text among them.
  input?: unknown;
  // An edit an external agent described as a diff instead (requestOf).
  change?: { oldText: string; newText: string };
  // What it asks beyond the call: a helper's agent, mode and task (HRN-023).
  detail?: string;
  // The subagent of the agent's own that asks, when one does (HRN-025).
  subagent?: { name: string } | null;
  // The guard hook that failed, when that is why it asks (EXT-005).
  hookFailed?: string;
  leavesSandbox?: boolean;
  options: PhoneOption[];
  onLaptop: boolean;
}

export interface PhoneAttention {
  sessionId: string;
  requests: PhoneRequest[];
  error?: string;
  stuck?: string;
}

// Picture is one picture of a message, base64 encoded, as the engine takes and gives it.
export interface Picture {
  mediaType: string;
  data: string;
}

export interface Summary {
  sessions: PhoneSession[];
  attention: PhoneAttention[];
}

async function call<T>(method: "GET" | "POST", path: string, body?: unknown): Promise<T> {
  const r = await fetch(path, {
    method,
    credentials: "omit",
    headers: { ...authHeaders(), ...(method === "POST" ? { "Content-Type": "application/json", "X-Freeloop-Phone": "1" } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (r.status === 401) {
    localStorage.removeItem(KEY);
    throw new Unpaired();
  }
  if (r.status === 429) throw new SlowDown(retryAfter(r.headers.get("Retry-After")));
  const j = await r.json().catch(() => ({}));
  const { error, passkey } = j as { error?: string; passkey?: Exclude<Need, ""> };
  if (r.status === 403 && passkey) throw new PasskeyNeeded(passkey, error ?? r.statusText);
  if (!r.ok) throw new Error(error ?? r.statusText);
  return j as T;
}

export const api = {
  // The code is good for seconds more.
  pair: (code: string, name: string) => call<{ id: string; seconds: number }>("POST", "/api/pair", { code, name }),
  // The key comes once, with the answer "allowed", and is kept here.
  pairAnswer: async (id: string) => {
    const r = await call<{ answer: PairAnswer; token?: string }>("GET", `/api/pair/${encodeURIComponent(id)}`);
    if (r.answer === "allowed" && r.token) localStorage.setItem(KEY, r.token);
    return r.answer;
  },
  summary: () => call<Summary>("GET", "/api/summary"),
  // A message may carry pictures, or be pictures alone (issue 058).
  prompt: (sid: string, text: string, images: Picture[] = []) =>
    call<{ queued: boolean }>("POST", `/api/sessions/${encodeURIComponent(sid)}/prompt`, images.length > 0 ? { text, images } : { text }),
  attachment: (sid: string, name: string) => call<Picture>("GET", `/api/sessions/${encodeURIComponent(sid)}/attachments/${encodeURIComponent(name)}`),
  cancel: (sid: string) => call("POST", `/api/sessions/${encodeURIComponent(sid)}/cancel`, {}),
  decide: (requestId: string, optionId: string) => call("POST", "/api/decide", { requestId, optionId }),
  pushKey: () => call<{ key: string }>("GET", "/api/push/key"),
  pushSubscribe: (body: { endpoint: string; keys: { p256dh: string; auth: string } }) => call("POST", "/api/push/subscribe", body),
  pushUnsubscribe: () => call("POST", "/api/push/unsubscribe", {}),
  logout: () => call("POST", "/api/logout", {}).then((r) => (localStorage.removeItem(KEY), r)),
  passkey: () => call<{ need: Need; until?: string }>("GET", "/api/passkey"),
  passkeyChallenge: () => call<Challenge>("POST", "/api/passkey/challenge", {}),
  passkeyRegister: (body: ReturnType<typeof registration>) => call<{ until: string }>("POST", "/api/passkey/register", body),
  passkeyVerify: (body: ReturnType<typeof assertion>) => call<{ until: string }>("POST", "/api/passkey/verify", body),
};

// passkeyCeremony makes the phone's passkey or shows it, for a challenge the server
// gave, and hands the browser's answer to the server. It asks the browser before
// anything else, so call it straight from a tap: Safari asks for a passkey only then.
export function passkeyCeremony(ch: Challenge, creds: Pick<CredentialsContainer, "create" | "get"> = navigator.credentials): Promise<{ until: string }> {
  const asked = "create" in ch ? creds.create({ publicKey: creationOptions(ch.create) }) : creds.get({ publicKey: requestOptions(ch.get) });
  return asked.then((cred) => {
    if (!cred) throw new DOMException("no passkey was given", "NotAllowedError");
    return "create" in ch ? api.passkeyRegister(registration(cred as unknown as MadeCredential)) : api.passkeyVerify(assertion(cred as unknown as ShownCredential));
  });
}

// follow reads a server-sent stream with fetch, so the key goes as a header, and takes
// it up again after a pause when it drops, from the last message's ID. It tells onLost
// each time the connection ends or fails, and stops by itself on a refusal. The stream is
// open only while the page is shown (whileShown): hidden, as on a locked phone, it is
// closed, so the computer pushes to the phone instead (issue 076), and shown again it
// goes on from where it was. Closed so, it was not lost: onLost hears nothing.
export function follow(url: string, on: (m: SSEMessage) => void, onLost: () => void, page: Shown = document): () => void {
  let lastId = "";
  return whileShown(page, () => {
    const abort = new AbortController();
    void (async () => {
      let attempt = 0;
      while (!abort.signal.aborted) {
        try {
          const r = await fetch(url, {
            credentials: "omit",
            signal: abort.signal,
            headers: { ...authHeaders(), ...(lastId ? { "Last-Event-ID": lastId } : {}) },
          });
          if (r.status === 401) {
            localStorage.removeItem(KEY);
            onLost();
            return;
          }
          if (!r.ok || !r.body) throw new Error(r.statusText);
          const reader = r.body.getReader();
          const decoder = new TextDecoder();
          let rest = "";
          for (;;) {
            const { done, value } = await reader.read();
            if (done) break;
            attempt = 0;
            const out = parseSSE(rest, decoder.decode(value, { stream: true }));
            rest = out.rest;
            for (const m of out.messages) {
              if (m.id) lastId = m.id;
              on(m);
            }
          }
        } catch {
          if (abort.signal.aborted) return;
        }
        if (abort.signal.aborted) return;
        onLost();
        await new Promise((resolve) => setTimeout(resolve, reconnectDelay(attempt++)));
      }
    })();
    return () => abort.abort();
  });
}

// followSummary calls back with every summary the server sends; each connection
// starts with a whole summary.
export function followSummary(on: (s: Summary) => void, onLost: () => void): () => void {
  return follow(
    "/api/stream",
    (m) => {
      if (m.event === "summary") on(JSON.parse(m.data));
    },
    onLost,
  );
}

// followSession calls back with a session's events from after, or with tail from its last
// tail events (issue 046); on a reconnect it sends the last event's ID, and the server
// goes on from there.
export function followSession(sid: string, after: number, on: (ev: TranscriptEvent) => void, onLost: () => void, tail = 0): () => void {
  return follow(
    `/api/sessions/${encodeURIComponent(sid)}/stream?after=${after}${tail > 0 ? `&tail=${tail}` : ""}`,
    (m) => {
      if (m.event === "event") on(JSON.parse(m.data));
    },
    onLost,
  );
}
