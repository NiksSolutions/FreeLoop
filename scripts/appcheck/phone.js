// The phone app (GUI-052) at an iPhone's width, 390 px, on the session phonesession.ts
// writes (issue 057), with a phone paired by a key put in the page's storage before it
// loads (APPCHECK_INIT), and its passkey last shown 19 hours ago, which a stand-in
// authenticator shows when asked (phone-authenticator.js). Helpers are in lib.js.
const snap = (name) => window.webkit.messageHandlers.snap?.postMessage(name)?.catch(() => {});
const rgb = (hex) => `rgb(${parseInt(hex.slice(1, 3), 16)}, ${parseInt(hex.slice(3, 5), 16)}, ${parseInt(hex.slice(5, 7), 16)})`;
const box = (el) => el.getBoundingClientRect();
// lines is how many lines an element's text takes.
const lines = (el) => {
  const r = document.createRange();
  r.selectNodeContents(el);
  return new Set([...r.getClientRects()].filter((q) => q.width > 0).map((q) => Math.round(q.top))).size;
};

await until("the tabs", () => withText(".phone-tabs button", "Sessions"));
withText(".phone-tabs button", "Sessions").click();
(await until("the session", () => withText(".phone-session", "Check phone session"))).click();
await until("the conversation", () => all(".phone-agent").length >= 3 && all(".phone-tool").length >= 3, 30000);
await sleep(300);

await step("nothing is wider than the phone", async () => {
  const width = document.documentElement.clientWidth;
  check("the page does not scroll sideways", document.scrollingElement.scrollWidth <= width, `${document.scrollingElement.scrollWidth} px against ${width}`);
  // What scrolls inside its own box may be wider; the box may not.
  const inScroller = (el) => !!el.parentElement?.closest(".md-table, .md-code pre");
  const wide = all(".phone-session-screen *").filter((el) => !inScroller(el) && box(el).right > width + 1);
  check("no element reaches past the screen's edge", wide.length === 0, wide.slice(0, 5).map((el) => `${el.tagName.toLowerCase()}.${el.className} to ${Math.round(box(el).right)} px`).join(", "));
  // Nor does text spill out of its box: a hash in a notice did, on a real iPhone, and the
  // page clipping what spills sideways must not hide it here.
  const spill = all(".phone-session-screen *").filter((el) => !el.closest(".md-table, .md-code pre") && getComputedStyle(el).overflowX === "visible" && el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0);
  check("no text spills out of its box", spill.length === 0, spill.slice(0, 5).map((el) => `${el.tagName.toLowerCase()}.${el.className} ${el.scrollWidth} in ${el.clientWidth}`).join(", "));
  const table = document.querySelector(".phone-agent .md-table");
  check("a wide table scrolls in its own box", table && table.scrollWidth > table.clientWidth && getComputedStyle(table).overflowX === "auto", table && `${table.scrollWidth} in ${table.clientWidth}`);
  const broken = all(".phone-agent .md-table th, .phone-agent .md-table td").filter((c) => !/\s/.test(c.textContent.trim()) && lines(c) > 1);
  check("no table cell breaks a word", broken.length === 0, broken.map((c) => c.textContent).join(", "));
  const pre = document.querySelector(".phone-agent .md-code pre");
  check("a long code line scrolls in its own box", pre && getComputedStyle(pre).whiteSpace === "pre" && pre.scrollWidth > pre.clientWidth && getComputedStyle(pre).overflowX === "auto", pre && `${getComputedStyle(pre).whiteSpace}, ${pre.scrollWidth} in ${pre.clientWidth}`);
  const copy = document.querySelector(".phone-agent .md-code-bar button");
  check("a code block's Copy button fits its bar", copy && box(copy).height <= 34, copy && `${Math.round(box(copy).height)} px tall`);
});

await step("a tool call is one line, its mark beside its title", async () => {
  const tools = all(".phone-tool");
  const off = tools.filter((t) => {
    const mark = t.querySelector(".phone-tool-mark");
    const title = t.querySelector(".phone-tool-title");
    return !mark || !title || Math.abs(box(mark).top + box(mark).height / 2 - (box(title).top + box(title).height / 2)) > 4 || lines(title) > 1;
  });
  check("each mark stands beside its title, on one line", tools.length >= 3 && off.length === 0, off.map((t) => t.textContent.slice(0, 40)).join(" | "));
  const long = tools.find((t) => t.textContent.includes("Application Support"));
  long.querySelector("summary").click();
  const full = () => long.querySelector(".phone-tool-full");
  await soon("tapping a tool shows its whole title", () => long.open && full() && full().textContent.includes("limit_test.go") && full().scrollWidth <= full().clientWidth + 1, () => full()?.textContent);
  long.querySelector("summary").click();
});

await step("messages read as on the desktop", async () => {
  const agent = all(".phone-agent").find((m) => m.textContent.trim() === "Will do.");
  const user = all(".phone-user").find((m) => m.textContent.includes("Push it when CI is green"));
  check("an agent message is text, not a bubble", agent && getComputedStyle(agent).backgroundColor === "rgba(0, 0, 0, 0)", agent && getComputedStyle(agent).backgroundColor);
  const screen = box(document.querySelector(".phone-conversation"));
  check("a user message is a framed bubble on the right", user && parseFloat(getComputedStyle(user).borderTopWidth) > 0 && screen.right - box(user).right < 24 && box(user).left - screen.left > 40, user && `${Math.round(box(user).left)} to ${Math.round(box(user).right)}`);
  const text = getComputedStyle(document.body).color;
  check("the text is in the desktop's colour", [rgb("#1d1f23"), rgb("#cdd6f4")].includes(text), text);
  const p = agent?.querySelector("p");
  check("a one-line reply has no extra space around it", p && getComputedStyle(p).marginTop === "0px" && getComputedStyle(p).marginBottom === "0px", p && `${getComputedStyle(p).marginTop} and ${getComputedStyle(p).marginBottom}`);
  const code = all(".phone-agent .md p code")[0];
  check("inline code is marked", code && getComputedStyle(code).backgroundColor !== "rgba(0, 0, 0, 0)" && getComputedStyle(code).fontFamily.includes("mono"), code && getComputedStyle(code).fontFamily);
});

await step("the message box is one row and grows with what is typed", async () => {
  const composer = document.querySelector(".phone-composer");
  const field = composer.querySelector("textarea");
  const send = withText(".phone-composer button", "Send");
  check("the message box takes little of the screen", box(composer).height <= 90, `${Math.round(box(composer).height)} px of ${innerHeight}`);
  check("Send stands beside the box", send && box(send).top < box(field).bottom && box(send).left > box(field).left, send && `${Math.round(box(send).left)}, ${Math.round(box(send).top)}`);
  const before = box(field).height;
  type(field, "one\ntwo\nthree\nfour");
  await soon("it grows as lines are typed", () => box(field).height > before + 20, () => `${Math.round(before)} to ${Math.round(box(field).height)} px`);
  type(field, "");
  await soon("and shrinks again when emptied", () => Math.abs(box(field).height - before) < 2, () => `${Math.round(box(field).height)} px`);
  // Back to the list and in again, as on the computer (SES-023): the text went with the page.
  type(field, "half a thought");
  document.querySelector(".phone-back").click();
  (await until("the list", () => withText(".phone-session", "Check phone session"), 5000)).click();
  await until("the conversation again", () => all(".phone-agent").length >= 3 && all(".phone-tool").length >= 3, 30000);
  const again = document.querySelector(".phone-composer textarea");
  check("what was typed is there when the session is opened again", again.value === "half a thought", `it reads "${again.value}"`);
  type(again, "");
});

// Issue 156: a notification for another session took along what was on this one's screen, the
// passkey its message waited for too, which then sent the other's draft; and once a session
// was left, a second notification for it did nothing.
await step("a notification opens its session each time, with that session's draft", async () => {
  const field = () => document.querySelector(".phone-composer textarea");
  const prompt = () => document.querySelector(".phone-composer .phone-passkey");
  const title = () => document.querySelector(".phone-session-screen h1")?.textContent;
  const opened = (name) => until(`${name} to open`, () => title() === name, 5000).catch(() => null);
  // What a tap does to a page that is open: its address changes (sw.js).
  const tap = (address) => (location.hash = address);
  const first = { title: title(), address: location.hash };
  check("the address names the session shown", first.address.startsWith("#session=ses_"), first.address);
  document.querySelector(".phone-back").click();
  (await until("another session", () => all(".phone-session").find((s) => !s.textContent.includes(first.title)), 5000)).click();
  await until("it to open", () => title() && title() !== first.title && location.hash !== first.address, 5000);
  const other = { title: title(), address: location.hash };
  type(field(), "for the other one");
  tap(first.address);
  await opened(first.title);
  check("a notification for another session opens it, without this one's draft", title() === first.title && field().value === "", `${title()} with "${field()?.value}"`);
  type(field(), "for the first one");
  withText(".phone-composer button", "Send").click();
  await until("the passkey prompt", prompt, 10000);
  tap(other.address);
  await opened(other.title);
  check("nor with the passkey this one's message waits for", title() === other.title && !prompt(), prompt()?.textContent);
  check("each session's draft is still in its own", field().value === "for the other one", `it reads "${field().value}"`);
  type(field(), "");
  document.querySelector(".phone-back").click();
  await until("the list", () => !title(), 5000);
  check("a session that is left is not in the address", location.hash === "", location.hash);
  tap(other.address);
  await opened(other.title);
  check("a second notification for it opens it again", title() === other.title, title());
  tap(first.address);
  await opened(first.title);
  check("and the first one's draft waits there, not sent", field().value === "for the first one", `it reads "${field().value}"`);
  type(field(), "");
  await until("the conversation again", () => all(".phone-agent").length >= 3 && all(".phone-tool").length >= 3, 30000);
  await sleep(300);
});

// Issue 059: on a real iPhone the newest message slipped under the message box when the
// keyboard opened. The keyboard shrinks what the page can show; the window shrinking
// does the same here.
await step("the newest message stays in view while the reader is at the end", async () => {
  const resize = (h) => window.webkit.messageHandlers.resize.postMessage([innerWidth, h]);
  const composer = document.querySelector(".phone-composer");
  const field = composer.querySelector("textarea");
  const newest = () => all(".phone-conversation > *").filter((el) => box(el).height > 0).at(-1);
  const shows = () => box(newest()).bottom <= box(composer).top + 2;
  const where = () => `newest ends at ${Math.round(box(newest()).bottom)} px, the message box starts at ${Math.round(box(composer).top)}`;
  const tall = innerHeight;
  window.scrollTo(0, document.scrollingElement.scrollHeight);
  await soon("at the end, the newest message shows above the message box", () => shows(), () => where());
  await resize(tall - 300);
  await soon("the keyboard opening keeps it in view", () => shows(), () => where());
  type(field, "one\ntwo\nthree\nfour");
  await soon("so does the message box growing", () => shows(), () => where());
  type(field, "");
  await resize(tall);
  // A pause, not a wait: grown, the window shows the newest at once, and a scroll before
  // the page has heard of the new size is one it ignores (PhoneApp.tsx), so the step
  // after would start with the reader still taken to be at the end.
  await sleep(400);
  check("and the keyboard closing", shows(), where());
  // Scrolled up to read, the reader stays where they are.
  await heard(window, "scroll", () => window.scrollTo(0, document.scrollingElement.scrollHeight - innerHeight - 400));
  await sleep(300);
  const y = window.scrollY;
  await resize(tall - 300);
  await sleep(400);
  check("scrolled up, the keyboard opening leaves the view where the reader put it", Math.abs(window.scrollY - y) < 40 && !shows(), `${Math.round(y)} to ${Math.round(window.scrollY)} px`);
  await resize(tall);
  await sleep(400);
});

// Issue 060: with the keyboard open, an empty band stood between the message box and
// the keyboard: the room kept for the home bar, which the keyboard covers. A Mac keeps
// no such room, so the check gives the page an iPhone's.
await step("typing, the message box sits on the keyboard", async () => {
  const composer = document.querySelector(".phone-composer");
  const field = composer.querySelector("textarea");
  const room = () => parseFloat(getComputedStyle(composer).paddingBottom);
  document.documentElement.style.setProperty("--safe-bottom", "34px");
  await soon("not typing, it keeps the home bar's room", () => room() >= 40, () => `${room()} px`);
  field.focus();
  await soon("typing, that room goes, as the keyboard covers the home bar", () => room() <= 10, () => `${room()} px`);
  field.blur();
  await soon("and comes back when typing ends", () => room() >= 40, () => `${room()} px`);
  document.documentElement.style.removeProperty("--safe-bottom");
});

// Issue 076: a hidden page, as on a locked phone, holds no stream open, so the computer
// pushes to the phone; shown again, the streams open where they left off, and closing
// them is not taken for the computer being out of reach.
await step("hidden, the app closes its streams and opens them again when shown", async () => {
  const real = window.fetch;
  const streams = [];
  window.fetch = (input, init) => {
    const url = String(input instanceof Request ? input.url : input);
    if (/\/stream\b/.test(url)) streams.push({ url, signal: init?.signal, last: init?.headers?.["Last-Event-ID"] ?? "" });
    return real(input, init);
  };
  let state = "visible";
  const shown = Object.getOwnPropertyDescriptor(document, "visibilityState");
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  const set = (s) => {
    state = s;
    document.dispatchEvent(new Event("visibilitychange"));
  };
  try {
    set("hidden");
    await sleep(300);
    set("visible");
    const both = await until("both streams again", () => streams.length >= 2, 5000).catch(() => null);
    const session = streams.find((x) => x.url.includes("/api/sessions/"));
    check("shown again, the lists' and the session's streams open again", !!both && streams.some((x) => x.url.endsWith("/api/stream")) && !!session, streams.map((x) => x.url).join(", "));
    check("the session's stream goes on from where it was", !!session?.last, session?.last);
    set("hidden");
    await soon("hidden, both streams are closed", () => streams.length >= 2 && streams.every((x) => x.signal?.aborted), () => streams.map((x) => `${x.url}: ${x.signal?.aborted}`).join(", "));
    check("and the app does not say the computer is out of reach", !document.querySelector(".phone-unreachable"));
  } finally {
    set("visible");
    if (shown) Object.defineProperty(document, "visibilityState", shown);
    else delete document.visibilityState;
    window.fetch = real;
  }
  await until("the streams open again", () => streams.length >= 4, 5000).catch(() => null);
  await sleep(300);
  check("shown, still nothing says the computer is out of reach", !document.querySelector(".phone-unreachable"));
});

window.scrollTo(0, 0);
await sleep(100);
await snap("phone-conversation");

await step("pictures go from the phone", async () => {
  // A picture as the phone's photo picker or a pasted screenshot gives one: a PNG file.
  const canvas = document.createElement("canvas");
  canvas.width = 60;
  canvas.height = 40;
  canvas.getContext("2d").fillRect(0, 0, 60, 40);
  const png = await new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
  const files = (name) => {
    const dt = new DataTransfer();
    dt.items.add(new File([png], name, { type: "image/png" }));
    return dt;
  };
  check("the message box has a picture button", !!named(".phone-composer button", "Add a picture"));
  const input = document.querySelector('.phone-composer input[type="file"]');
  check("it opens the phone's photo picker", input && input.accept === "image/*" && input.multiple);
  input.files = files("shot.png").files;
  input.dispatchEvent(new Event("change", { bubbles: true }));
  const thumbs = () => all(".phone-pictures img");
  await until("the thumbnail", () => thumbs().length === 1, 5000);
  check("a chosen picture shows as a thumbnail", thumbs()[0]?.src.startsWith("data:image/png;base64,"));
  const field = document.querySelector(".phone-composer textarea");
  const idle = box(field).height;
  field.dispatchEvent(new ClipboardEvent("paste", { clipboardData: files("pasted.png"), bubbles: true, cancelable: true }));
  await until("the pasted picture", () => thumbs().length === 2, 5000).catch(() => null);
  check("a pasted picture is attached too", thumbs().length === 2, `${thumbs().length} thumbnails`);
  named(".phone-pictures button", `Remove picture ${thumbs().length}`)?.click();
  await until("one thumbnail", () => thumbs().length === 1, 3000).catch(() => null);
  check("a picture can be removed before sending", thumbs().length === 1);
  const send = withText(".phone-composer button", "Send");
  check("a picture alone can be sent", send && !send.disabled);
  send.click();
  // OQ-052: the phone last showed its passkey 19 hours ago (appcheck.sh), so the message
  // waits for it, with its picture, and goes once the stand-in shows it.
  const check18 = () => document.querySelector(".phone-composer .phone-passkey");
  const confirm = await until("the passkey prompt", () => check18() && withText("button", "Confirm with passkey", check18()), 10000).catch(() => null);
  check("the message waits for the phone's passkey, its last check 19 hours old", !!confirm && check18().textContent.includes("more than 18 hours ago"), check18()?.textContent);
  check("its picture waits with it", thumbs().length === 1, `${thumbs().length} thumbnails`);
  await snap("phone-passkey-check");
  await until("the challenge", () => confirm && !confirm.disabled, 5000).catch(() => null);
  confirm?.click();
  // Typed while it is on its way (issue 156).
  type(field, "and one more thing");
  await until("sent", () => !document.querySelector(".phone-pictures"), 10000);
  check("what was typed while the message was being sent stays", field.value === "and one more thing", `it reads "${field.value}"`);
  type(field, "");
  const asked = window.__passkeys.got[0];
  check(
    "the passkey was asked of this phone alone, for the tailnet name, its user verified",
    window.__passkeys.got.length === 1 && asked.rpId === "phone.test" && asked.userVerification === "required" && asked.allowCredentials.length === 1,
    JSON.stringify({ checks: window.__passkeys.got.length, rpId: asked?.rpId, uv: asked?.userVerification }),
  );
  check("and once shown, the prompt goes", !check18());
  const sent = await until("the message's picture", () => all(".phone-user .phone-sent-pictures img").find((i) => i.complete && i.naturalWidth > 0), 10000).catch(() => null);
  check("the sent message shows its picture, read back with the phone's key", !!sent);
  check("and says it came from the phone", sent?.closest(".phone-user").textContent.includes("From the phone (Check iPhone)"), sent?.closest(".phone-user").textContent);
  // The demo agent works on it, and asks before it writes.
  const stop = await until("Stop", () => named(".phone-composer button", "Stop"), 10000).catch(() => null);
  check("while the agent works, Stop stands beside a box still one row high", stop && Math.abs(box(field).height - idle) < 2 && box(stop).top < box(field).bottom, `${Math.round(box(field).height)} px against ${Math.round(idle)}`);
  sent?.scrollIntoView({ block: "center" });
  await sleep(100);
  await snap("phone-picture");
});

// OQ-052: within 18 hours of the check just made, an answer from the phone goes at once.
await step("a request is answered from the phone, without the passkey again", async () => {
  const card = await until("the agent's request", () => all(".phone-conversation .phone-request").find((c) => withText("button", "Allow once", c)), 20000).catch(() => null);
  check("the demo agent's request shows on the phone", !!card);
  if (!card) return;
  // What it would allow, not only the file's name (review of 2026-12-23).
  check("the card shows what the file would hold", card.textContent.includes("Written by the FreeLoop scripted demo."), card.textContent.slice(0, 200));
  const another = () => all(".phone-conversation .phone-request").find((c) => c !== card && withText("button", "Allow once", c));
  const early = earlyClick(another);
  withText("button", "Allow once", card).click();
  const answered = await until("answered", () => !card.isConnected || !withText("button", "Allow once", card), 10000).catch(() => null);
  check("Allow once goes at once", !!answered, card.textContent.slice(0, 120));
  check("and asks for no passkey", window.__passkeys.got.length === 1 && !document.querySelector(".phone-passkey"), `${window.__passkeys.got.length} checks`);
  // GUI-006: the second tap of a double tap finds the next request, and does not answer it.
  const next = await until("the next request", another, 20000);
  withText("button", "Allow once", next).dispatchEvent(early());
  await sleep(800);
  check("a tap made as the next request comes does not answer it", next.isConnected && !!withText("button:not(:disabled)", "Allow once", next), next.textContent.slice(0, 120));
});
return results;
