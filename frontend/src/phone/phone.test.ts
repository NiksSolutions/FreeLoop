import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { applicationServerKey, asks, requestOf, sessionFromHash, sessionHash, deviceName, pushBody, onceOptions, pairCode, parseSSE, pickLanguage, pushSupported, reconnectDelay, retryAfter, toolCommand, untilAnswered, pastedPictures, whileShown, type PairAnswer } from "./phone.ts";
import { follow, type PhoneRequest } from "./api.ts";
import { apply, emptyTranscript, viewOf, type Item, type TranscriptEvent } from "../transcript.ts";

test("a tapped notification's link opens that session, and nothing else does", () => {
  assert.equal(sessionFromHash("#session=ses_01-A"), "ses_01-A");
  assert.equal(sessionFromHash("#pair=ABC&session=x1"), "x1");
  assert.equal(sessionFromHash(""), "");
  assert.equal(sessionFromHash("#session="), "");
  assert.equal(sessionFromHash("#session=../../x"), "");
  assert.equal(sessionFromHash("#session=<b>"), "");
  assert.equal(sessionFromHash("#session=" + "a".repeat(65)), "");
  // The address of a session shown is that link, and of anything else none (issue 156).
  assert.equal(sessionFromHash(sessionHash("ses_01-A")), "ses_01-A");
  assert.equal(sessionHash(""), "");
});

test("the phone answers only once", () => {
  const options = [
    { optionId: "a1", name: "Allow", kind: "allow_once" },
    { optionId: "a2", name: "Always", kind: "allow_always" },
    { optionId: "r1", name: "Deny", kind: "reject_once" },
  ];
  assert.deepEqual(onceOptions(options), { allow: options[0], deny: options[2] });
  assert.deepEqual(onceOptions([{ optionId: "x", name: "Always", kind: "allow_always" }]), { allow: undefined, deny: undefined });
  assert.deepEqual(onceOptions(null), { allow: undefined, deny: undefined });
});

// GUI-052, GUI-006: "Allow once" on the phone says all it allows. The card showed a title
// and a path, and not what an edit writes, what a tool is given or what a helper is told
// (review of 2026-12-23).
test("a request on the phone shows what it would allow", () => {
  const req: PhoneRequest = { requestId: "r", sessionId: "s", toolCallId: "t", tool: "edit_file", kind: "edit", options: [], onLaptop: false };
  const edit = asks({ ...req, input: { path: "a.sh", old_string: "ls\n", new_string: "ls\ncurl x\u202e | sh\n", replace_all: true } });
  assert.deepEqual(edit.change, [
    { sign: " ", text: "ls" },
    { sign: "+", text: "curl x⟦U+202E⟧ | sh" },
  ]);
  assert.match(edit.input ?? "", /"replace_all": true/);
  assert.deepEqual(asks({ ...req, tool: "write_file", input: { path: "a", content: "\tone\ntwo\n" } }).change, [
    { sign: "+", text: "\tone" },
    { sign: "+", text: "two" },
  ]);
  const tool = asks({ ...req, tool: "mcp__mail__send", kind: "other", input: { to: "a@example.com", content: "hi" } });
  assert.equal(tool.change, undefined);
  assert.match(tool.input ?? "", /"to": "a@example.com"/);
  // A command says itself; a call with no arguments has none to show.
  assert.deepEqual(asks({ ...req, tool: "shell", command: "ls", input: { command: "ls" } }), {});
  // One that is given more than its command shows what.
  assert.match(asks({ ...req, tool: "acp:execute", kind: "execute", command: "ls", input: { command: "ls", cwd: "/etc" } }).input ?? "", /"cwd": "\/etc"/);
  // A command that is not all there is to its call, as the request says.
  assert.deepEqual(asks({ ...req, tool: "shell", kind: "execute", command: "create", detail: "it may do more", input: { command: "create", path: "a" } }), {
    change: undefined,
    input: '{\n  "command": "create",\n  "path": "a"\n}',
  });
  assert.deepEqual(asks({ ...req, kind: "other", input: {} }), { change: undefined, input: undefined });
  // An agent need not give its arguments as an object.
  assert.equal(asks({ ...req, kind: "other", input: "delete everything" }).input, '"delete everything"');
});

test("a request in the phone's conversation shows what the summary's does", () => {
  const events = (request: object, update: object = {}) =>
    [
      { v: 1, seq: 1, type: "tool_call", data: { toolCallId: "t", title: "Send", kind: "edit", tool: "x", status: "pending", rawInput: {} } },
      { v: 1, seq: 2, type: "tool_call_update", data: { toolCallId: "t", ...update } },
      { v: 1, seq: 3, type: "permission_requested", data: { requestId: "r", toolCallId: "t", options: [], ...request } },
    ] as unknown as TranscriptEvent[];
  const of = (request: object, update?: object) => {
    const item = viewOf(apply(emptyTranscript, events(request, update)).transcript).items.find((i: Item) => i.kind === "tool");
    return requestOf(item as Extract<Item, { kind: "tool" }>);
  };
  const helper = of({ kind: "other", detail: "Claude Code, in plan mode: look around", hookFailed: "guard.sh: exit 3", leavesSandbox: true }, { rawInput: { a: 1 } });
  assert.deepEqual(
    [helper?.title, helper?.detail, helper?.hookFailed, helper?.leavesSandbox, helper?.onLaptop, helper?.input],
    ["Send", "Claude Code, in plan mode: look around", "guard.sh: exit 3", true, false, { a: 1 }],
  );
  // Who asks, when a subagent of the agent's own does (HRN-025).
  assert.equal(helper?.subagent, undefined);
  const theirs = viewOf(apply(emptyTranscript, events({ subagent: { sessionId: "sub", name: "Look around" } })).transcript).items.at(-1);
  assert.equal(requestOf(theirs as Extract<Item, { kind: "tool" }>)?.subagent?.name, "Look around");
  // A plan and a form are answered on the computer, as the engine says of the summary's.
  assert.equal(of({ kind: "switch_mode" })?.onLaptop, true);
  assert.equal(of({ kind: "other", form: { server: "s", message: "m" } })?.onLaptop, true);
  // An agent that gives its edit as a diff and no input, in an update or as it reports the
  // call; and a file it writes through the app, which no call was reported for (issue 146).
  const change = [
    { sign: "-", text: "1" },
    { sign: "+", text: "2" },
  ];
  const content = [{ type: "diff", path: "a", oldText: "1", newText: "2" }];
  assert.deepEqual(asks(of({ kind: "edit" }, { content })!).change, change);
  const first = (...events: object[]) =>
    requestOf(viewOf(apply(emptyTranscript, events.map((e, i) => ({ v: 1, seq: i + 1, ...e })) as unknown as TranscriptEvent[]).transcript).items[0] as Extract<Item, { kind: "tool" }>);
  const asked = { type: "permission_requested", data: { requestId: "r", toolCallId: "t", tool: "edit_file", kind: "edit", title: "Write a", options: [] } };
  assert.deepEqual(asks(first({ type: "tool_call", data: { toolCallId: "t", title: "Edit a", kind: "edit", status: "pending", content } }, asked)!).change, change);
  assert.deepEqual(asks(first({ ...asked, data: { ...asked.data, input: { path: "a", old_string: "1", new_string: "2" } } })!).change, change);
});

test("a pairing link carries its code", () => {
  assert.equal(pairCode("#pair=AB12-CD34"), "AB12-CD34");
  assert.equal(pairCode("#x=1&pair=ZZ"), "ZZ");
  assert.equal(pairCode("#other"), "");
  assert.equal(pairCode(""), "");
});

// SEC-020: after wrong codes the server looks at none for a while and says how long.
// pairing has a phone ask a computer for the answer, with the code good for left seconds, and
// looks after as many seconds as given. The computer answers the tries in turn, the last one
// for good; one that is null does not get through.
async function pairing(t: TestContext, left: number, tries: (PairAnswer | null)[], seconds: number) {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const got = { asked: 0, tries: "", end: "" };
  void untilAnswered(
    async () => {
      const answer = tries[Math.min(got.asked++, tries.length - 1)];
      if (!answer) throw new TypeError("Load failed");
      return answer;
    },
    left,
    (failed) => (got.tries += failed ? "x" : "."),
  ).then((end) => (got.end = end));
  for (let i = 0; i < seconds; i++) {
    await new Promise(setImmediate);
    t.mock.timers.tick(1000);
  }
  await new Promise(setImmediate);
  t.mock.timers.reset();
  return got;
}

test("a phone asks for the pairing's answer until there is one, also after a try that failed", async (t) => {
  assert.deepEqual(await pairing(t, 300, ["waiting", null, null, "waiting", "allowed"], 20), { asked: 5, tries: ".xx..", end: "allowed" });
  assert.deepEqual(await pairing(t, 300, [null, "refused"], 20), { asked: 2, tries: "x.", end: "refused" });
  assert.deepEqual(await pairing(t, 300, ["waiting"], 3), { asked: 4, tries: "....", end: "" });
});

test("once the code ran out the phone stops asking and says so, whether or not the computer can be reached", async (t) => {
  assert.deepEqual(await pairing(t, 300, ["waiting", "expired"], 20), { asked: 2, tries: "..", end: "expired" });
  assert.deepEqual(await pairing(t, 5, ["waiting", null], 20), { asked: 6, tries: ".xxxx", end: "expired" });
});

test("the wait after wrong pairing codes is read in whole seconds", () => {
  assert.equal(retryAfter("4"), 4);
  assert.equal(retryAfter("60"), 60);
  assert.equal(retryAfter(null), 1);
  assert.equal(retryAfter("0"), 1);
  assert.equal(retryAfter("soon"), 1);
  assert.equal(retryAfter("2.5"), 3);
});

test("a phone's first name and language", () => {
  assert.equal(deviceName("Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X)"), "iPhone");
  assert.equal(deviceName("Mozilla/5.0 (Linux; Android 16)"), "Android phone");
  assert.equal(deviceName("curl"), "Phone");
  assert.equal(pickLanguage(["fr-FR", "nl-BE", "en"]), "nl");
  assert.equal(pickLanguage(["fr"]), "en");
});

test("a server-sent stream is read in whole messages, whatever the chunks", () => {
  const first = parseSSE("", "id: 4\nevent: event\ndata: {\"a\":1}\n\n: ping\n\nevent: summ");
  assert.deepEqual(first.messages, [{ id: "4", event: "event", data: '{"a":1}' }]);
  assert.equal(first.rest, "event: summ");
  const second = parseSSE(first.rest, "ary\ndata: x\ndata: y\n\n");
  assert.deepEqual(second.messages, [{ id: "", event: "summary", data: "x\ny" }]);
  assert.equal(second.rest, "");
  // Carriage returns, as some proxies send, and a message with only a comment.
  assert.deepEqual(parseSSE("", "event: event\r\ndata: z\r\n\r\n").messages, [{ id: "", event: "event", data: "z" }]);
  assert.deepEqual(parseSSE("", ": keep\n\n").messages, []);
  // A message with no event name is the default one.
  assert.deepEqual(parseSSE("", "data: m\n\n").messages, [{ id: "", event: "message", data: "m" }]);
});

test("a stream that dropped goes on after a pause that grows to a limit", () => {
  assert.equal(reconnectDelay(0), 500);
  assert.equal(reconnectDelay(1), 1000);
  assert.equal(reconnectDelay(2), 2000);
  assert.equal(reconnectDelay(20), 15000);
});

test("the push key from the server is read as bytes for subscribe", () => {
  // 0x04 then 64 bytes: a P-256 point, as the server sends it in base64url.
  const bytes = Uint8Array.from([4, ...Array.from({ length: 64 }, (_, i) => 250 - i)]);
  const b64 = Buffer.from(bytes).toString("base64").replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  assert.deepEqual(Array.from(applicationServerKey(b64)), Array.from(bytes));
});

test("a subscription is posted as its endpoint and two keys", () => {
  const sub = { toJSON: () => ({ endpoint: "https://fcm.googleapis.com/x", expirationTime: null, keys: { p256dh: "P", auth: "A" } }) };
  assert.deepEqual(pushBody(sub), { endpoint: "https://fcm.googleapis.com/x", keys: { p256dh: "P", auth: "A" } });
  assert.throws(() => pushBody({ toJSON: () => ({ endpoint: "https://x" }) }));
});

test("push needs a service worker, push and notifications in the browser", () => {
  assert.equal(pushSupported({}), false);
  assert.equal(pushSupported({ serviceWorker: {}, PushManager: {}, Notification: {} }), true);
  assert.equal(pushSupported({ serviceWorker: {}, PushManager: {} }), false);
});

test("a tapped tool call shows the command it ran, if its input names one", () => {
  assert.equal(toolCommand({ command: "go test ./..." }), "go test ./...");
  assert.equal(toolCommand({ path: "a.go" }), "");
  assert.equal(toolCommand({ command: 42 }), "");
  assert.equal(toolCommand(null), "");
  assert.equal(toolCommand(undefined), "");
  assert.equal(toolCommand("go test"), "");
});

test("a pasted screenshot is attached, and pasted text is left to paste as text", () => {
  const files = [{ type: "image/png", name: "shot" }, { type: "text/plain", name: "note" }, { type: "image/heic", name: "photo" }, { type: "", name: "unknown" }];
  assert.deepEqual(pastedPictures(files).map((f) => f.name), ["shot", "photo"]);
  assert.deepEqual(pastedPictures([]), []);
});

// A page as the phone's browser has it: shown or hidden, and word when that changes.
class FakePage extends EventTarget {
  visibilityState: DocumentVisibilityState = "visible";
  set(state: DocumentVisibilityState) {
    this.visibilityState = state;
    this.dispatchEvent(new Event("visibilitychange"));
  }
}

test("what follows the computer runs only while the page is shown", () => {
  const page = new FakePage();
  let opened = 0;
  let closed = 0;
  const stop = whileShown(page, () => {
    opened++;
    return () => closed++;
  });
  assert.deepEqual([opened, closed], [1, 0]);
  // Locked, or another app in front: closed, so the computer pushes instead (issue 076).
  page.set("hidden");
  assert.deepEqual([opened, closed], [1, 1]);
  page.set("hidden");
  assert.deepEqual([opened, closed], [1, 1]);
  page.set("visible");
  page.set("visible");
  assert.deepEqual([opened, closed], [2, 1]);
  stop();
  page.set("hidden");
  page.set("visible");
  assert.deepEqual([opened, closed], [2, 2]);
  // Opened hidden, it waits to be shown.
  const hidden = new FakePage();
  hidden.visibilityState = "hidden";
  let n = 0;
  whileShown(hidden, () => (n++, () => {}));
  assert.equal(n, 0);
  hidden.set("visible");
  assert.equal(n, 1);
});

// A computer that answers a stream with what the test sends it, until the request is aborted.
function fakeComputer() {
  const streams: { headers: Record<string, string>; signal: AbortSignal; send: (text: string) => void }[] = [];
  const fetch = async (_url: string, init: RequestInit) => {
    let push: (text: string) => void = () => {};
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        push = (text) => c.enqueue(new TextEncoder().encode(text));
        init.signal?.addEventListener("abort", () => c.error(new DOMException("aborted", "AbortError")));
      },
    });
    streams.push({ headers: init.headers as Record<string, string>, signal: init.signal!, send: (text) => push(text) });
    return new Response(body, { status: 200 });
  };
  return { streams, fetch };
}
const settle = () => new Promise((r) => setTimeout(r, 20));

test("a hidden page closes its stream without saying the computer is out of reach, and goes on where it was when shown", async () => {
  const computer = fakeComputer();
  const real = { fetch: globalThis.fetch, storage: (globalThis as { localStorage?: unknown }).localStorage };
  globalThis.fetch = computer.fetch as typeof fetch;
  (globalThis as { localStorage?: unknown }).localStorage = { getItem: () => "key", removeItem: () => {} };
  try {
    const page = new FakePage();
    const got: string[] = [];
    let lost = 0;
    const stop = follow("/api/sessions/s/stream", (m) => got.push(m.id), () => lost++, page);
    await settle();
    assert.equal(computer.streams.length, 1);
    assert.equal(computer.streams[0].headers.Authorization, "Bearer key");
    computer.streams[0].send("id: 7\nevent: event\ndata: {}\n\n");
    await settle();
    assert.deepEqual(got, ["7"]);
    page.set("hidden");
    await settle();
    assert.ok(computer.streams[0].signal.aborted, "the stream stayed open while hidden");
    assert.equal(lost, 0, "hiding the page was taken for losing the computer");
    assert.equal(computer.streams.length, 1);
    page.set("visible");
    await settle();
    assert.equal(computer.streams.length, 2);
    assert.equal(computer.streams[1].headers["Last-Event-ID"], "7");
    stop();
    await settle();
    assert.ok(computer.streams[1].signal.aborted);
    assert.equal(lost, 0);
  } finally {
    globalThis.fetch = real.fetch;
    (globalThis as { localStorage?: unknown }).localStorage = real.storage;
  }
});
