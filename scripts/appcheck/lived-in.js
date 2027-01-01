// The second pass of the app check: the same app on a data folder set up the way a
// user's looks after weeks of use, not a fresh one (scripts/appcheck.sh, "lived-in").
// A default profile on an external agent, a global rule allowing shell, dozens of
// skills with long descriptions, a default token optimizer, a hook written by hand, an
// MCP server that cannot start, an agent of the user's own, many sessions. Bugs it was
// written for passed the fresh pass and broke here: the demo ran on the default
// profile's agent, and the palette filled with the agent's skills. Helpers are in lib.js.

await until("the session list", () => all(".session-row").length >= 30, 20000);

await step("a lived-in app opens without errors", async () => {
  await sleep(1500);
  const errors = all(".banner.error").map((b) => b.textContent.trim());
  check("no error banner", errors.length === 0, errors.join(" | "));
  const problems = withText(".banner.warn", "Configuration problems");
  check("the configuration reads without problems", !problems, problems?.textContent);
  check("every session is listed", all(".session-row").length >= 30, `${all(".session-row").length} rows`);
});

await step("a built-in style chosen before an update takes up the update's colours", async () => {
  // GUI-053: Nord chosen when the app held only its accent, with no fingerprint: the rest
  // of Nord comes in without asking, and the style is not marked changed.
  const bg = () => getComputedStyle(document.documentElement).getPropertyValue("--bg").trim();
  await until("Nord's background", () => bg() === "#2e3440", 10000).catch(() => {});
  check("the rest of Nord is taken up", bg() === "#2e3440", bg());
  document.querySelector(".settings-link").click();
  (await until("the Appearance page", () => withText(".settings-nav button", "Appearance"))).click();
  const select = await until("the style", () => document.querySelector(".style-picker select.style-select"), 8000);
  check("and Nord is not marked changed", select.selectedOptions[0]?.textContent === "Nord", select.selectedOptions[0]?.textContent);
  document.querySelector(".settings-nav .settings-back").click();
  await sleep(200);
});

await step("a global rule allows any shell command", async () => {
  // Added in the app, as a user does: one written into rules.yaml by hand waits for approval.
  await openPalette("Policy");
  (await until("the entry", () => all(".palette-item").find((i) => i.querySelector(".palette-title")?.textContent === "Policy"), 4000)).click();
  const effect = await until("the rule form", () => named("select", "Effect"), 8000);
  const choose = (el, value) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(el, value);
    el.dispatchEvent(new Event("change", { bubbles: true }));
  };
  choose(effect, "allow");
  choose(named("select", "Tool"), "shell");
  type(await until("the command", () => named("input", "Command")), "*");
  await sleep(100);
  withText("button", "Add rule").click();
  await until("the rule", () => all(".rule-list li, ul li").some((li) => /allow\s+shell/i.test(li.textContent)), 5000);
  check("the global rule is in place", true);
});

// The made-up long session (issue 040, 80,000 events). It opens at its end (issue 046):
// the window reads its last events, draws the last few hundred items and reads what came
// before a moment later, a page at a time. The time from a click to the end drawn is
// held to a second, on a slower machine (CI, APPCHECK_SLOW) printed. It is the app's
// own count (the probe's drawn), since the check's timers wait a second each while
// the window is behind others.
const conversationOf = (pane) => pane.querySelector(".conversation");
const firstDrawn = (c) => [...c.children].find((el) => el.matches("[data-item], details.tool-run"));
const keyOf = (el) => el?.getAttribute("data-item") ?? el?.querySelector("[data-item]")?.getAttribute("data-item");
const searchBox = () => document.querySelector('.filter-search input[type="search"]');
const searchFor = (q) => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(searchBox(), q);
  searchBox().dispatchEvent(new Event("input", { bubbles: true }));
};
const longHits = () => {
  const li = all(".search-session").find((s) => s.textContent.includes("Long session"))?.closest("li");
  const found = li ? all("button.search-hit", li) : [];
  return found.length > 0 && found;
};

await step("the long session opens at its end, in under a second", async () => {
  window.__freeloopCount = { renders: 0, events: 0 };
  const t0 = performance.now();
  openSession("Long session");
  const pane = await until("the long session", () => activePane().querySelector(".session-titleline h2")?.textContent === "Long session" && activePane(), 8000);
  // The end is drawn when a turn's stop line is there and the view sits at the bottom.
  await until("the end of the long session", () => {
    const c = conversationOf(pane);
    return c && all(".turn-stop", pane).length > 0 && toTheEnd(c) < 40;
  }, 120000);
  const ms = Math.round((window.__freeloopCount.drawn ?? performance.now()) - t0);
  delete window.__freeloopCount;
  const drawn = all("[data-item]", pane).length;
  if (slowMachine) check(`the long session's end is drawn after ${ms} ms (a slow machine, so not held to a second)`, true);
  else check(`the long session's end is drawn after ${ms} ms, under a second`, ms < 1000, `${ms} ms`);
  check(`it draws a few hundred items, not all of them (${drawn})`, drawn > 0 && drawn < 1500, `${drawn} items`);
  const first = keyOf(firstDrawn(conversationOf(pane)));
  await until("what came before read", () => !conversationOf(pane).hasAttribute("data-partial"), 120000);
  await sleep(300);
  const c = conversationOf(pane);
  check(`what came before is read after ${Math.round(performance.now() - t0)} ms, and moves nothing drawn`, keyOf(firstDrawn(c)) === first && toTheEnd(c) < 40, `first ${first} then ${keyOf(firstDrawn(c))}, ${Math.round(toTheEnd(c))} px from the end`);
});

await step("scrolling up draws earlier items, the place kept", async () => {
  const pane = activePane();
  const c = conversationOf(pane);
  const before = all("[data-item]", pane).length;
  check("above what is drawn, a button draws earlier messages", !!withText("button.link", "Show earlier messages", pane));
  // As a reader scrolls: the wheel first, so the view stops following the end.
  c.dispatchEvent(new WheelEvent("wheel", { deltaY: -600, bubbles: true }));
  c.scrollTop = 0;
  const first = firstDrawn(c);
  const y0 = first.getBoundingClientRect().top;
  await until("earlier items", () => all("[data-item]", pane).length > before, 5000);
  await sleep(500);
  // The items drawn above settle to their heights in steps, each step keeping what is
  // in view where it is; tens of pixels is that settling, a jump is the whole height.
  const moved = Math.round(first.getBoundingClientRect().top - y0);
  check(`earlier items are drawn above (${before} to ${all("[data-item]", pane).length})`, first.isConnected && c.scrollTop > 0, `scrollTop ${c.scrollTop}`);
  check(`what was first stays where it was (moved ${moved} px)`, Math.abs(moved) < 100, `moved ${moved} px`);
});

await step("a search hit far back in the long session opens there, and the end is a click away", async () => {
  searchFor("function");
  // The app indexes the long session for search as it starts, from its file.
  const hits = await until("hits in the long session", longHits, 60000).catch(() => null);
  if (!hits) {
    check("the long session has search hits", false, "none within 60 s");
    searchFor("");
    return;
  }
  const far = hits.reduce((a, b) => (Number(a.dataset.seq) < Number(b.dataset.seq) ? a : b));
  const seq = Number(far.dataset.seq);
  const t0 = performance.now();
  far.click();
  const pane = activePane();
  const found = await until("the hit drawn and marked", () => pane.querySelector(".found"), 15000).catch(() => null);
  const ms = Math.round(performance.now() - t0);
  const c = conversationOf(pane);
  const r = found?.getBoundingClientRect();
  const v = c.getBoundingClientRect();
  check(`the hit at seq ${seq} is drawn and in view after ${ms} ms`, !!r && r.bottom > v.top && r.top < v.bottom, r ? `${Math.round(r.top)} to ${Math.round(r.bottom)} in ${Math.round(v.top)} to ${Math.round(v.bottom)}` : "not drawn");
  const drawn = all("[data-item]", pane).length;
  check(`it draws what is around it, not all that follows (${drawn})`, drawn > 0 && drawn < 1500, `${drawn} items`);
  const toEnd = withText("button.link", "Go to the end", pane);
  check("below it, a button goes back to the end", !!toEnd);
  toEnd?.click();
  await until("back at the end", () => !withText("button.link", "Go to the end", pane) && toTheEnd(c) < 40, 10000).catch(() => null);
  check("Go to the end draws the end again", !withText("button.link", "Go to the end", pane) && toTheEnd(c) < 40, `${Math.round(toTheEnd(c))} px from the end`);
  searchFor("");
  await until("the search cleared", () => all(".session-row").length >= 30, 5000);
});

await step("the palette stays short with many skills and sessions", async () => {
  openSession("Work 30");
  await until("a session", () => activePane().querySelector(".session-titleline h2")?.textContent === "Work 30", 8000);
  const box = await openPalette("");
  const rest = all(".palette-heading").map((h) => h.textContent);
  check("before typing, only the short sections", rest.every((h) => ["Waiting for you", "Actions", "Recent sessions", "Go to"].includes(h)), rest.join(", "));
  check("at most five recent sessions", all('.palette-section[aria-label="Recent sessions"] .palette-item').length <= 5);
  for (const q of ["se", "data", "review", "a"]) {
    await openPalette(q);
    const big = all(".palette-section").filter((s) => s.querySelectorAll(".palette-item").length > 6);
    check(`a search for "${q}" shows a few of each group`, big.length === 0, big.map((s) => s.getAttribute("aria-label")).join(", "));
  }
  await openPalette("/");
  const slash = all(".palette-heading").map((h) => h.textContent);
  check("a slash lists only the agent's commands", slash.every((h) => h === "Agent commands"), slash.join(", "));
  box.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
  await until("the palette to close", () => !document.querySelector(".palette"), 4000);
});

await step("the demo runs the tour, not the default profile's agent", async () => {
  await openPalette("Try the demo");
  // Calls to the engine slower than a second while it waits, for a miss to name.
  const slow = [];
  const realFetch = window.fetch;
  window.fetch = async (u, o) => {
    const at = performance.now();
    try {
      return await realFetch(u, o);
    } finally {
      const ms = performance.now() - at;
      if (ms > 1000) slow.push(`${Math.round(ms)} ms: ${String(o?.body ?? u).slice(0, 80)}`);
    }
  };
  (await until("the palette entry", () => withText(".palette-item", "Try the demo"), 4000)).click();
  // Within a second on a Mac; CI's runner, ten times slower at the long session above,
  // took more than 20 seconds. The time is printed, and a miss says what was there.
  const t0 = performance.now();
  const banner = await until("the demo banner", () => withText(".demo-banner", "This is the demo"), 90000)
    .catch((e) => {
      const ws = document.querySelector(".workspace");
      const row = all(".session-row").find((r) => r.textContent.includes("Demo: your policy at work"));
      throw new Error(
        `${e.message}; title "${document.title}", ` +
          `workspace ${ws ? `"${ws.textContent.replace(/\s+/g, " ").slice(0, 60)}"` : "not drawn"}, ` +
          `empty panes ${all(".pane-empty").length}, sessions shown "${all(".session-titleline h2").map((h) => h.textContent).join("|")}", ` +
          `the demo ${row ? `listed, ${row.getAttribute("aria-current") === "true" ? "open" : "not open"}, ${row.hasAttribute("data-shown") ? "in a pane" : "in no pane"}` : "not listed"}, ` +
          `errors "${all(".banner.error").map((b) => b.textContent.trim()).join(" | ")}", slow calls [${slow.join("; ")}]`,
      );
    })
    .finally(() => {
      window.fetch = realFetch;
    });
  check(`the demo has its banner, after ${Math.round(performance.now() - t0)} ms`, !!banner);
  const pane = activePane();
  const header = pane.querySelector(".session-header")?.textContent ?? "";
  check("the demo runs on the tour", header.includes("freeloop-tour") && !/OpenCode\s·/.test(header), header.slice(0, 120));
  const asked = [];
  await until("the closing message", () => {
    for (const b of all(".approval-buttons button", pane)) {
      if (b.textContent.includes("Allow once") && !b.disabled) {
        asked.push(b.closest(".approval").textContent);
        b.click();
      }
    }
    return withText(".msg-agent, .md", "That is the tour", pane);
  }, 45000);
  check("the tour asks about notes.md and .env", asked.length === 2 && asked.some((t) => t.includes("notes.md")) && asked.some((t) => t.includes(".env")), asked.map((t) => t.slice(0, 60)).join(" | "));
  const refused = all(".conversation .decision-denied", pane).map((d) => d.textContent.trim());
  check("git push is refused by the rule, over the global allow", refused.includes("denied by rule"), refused.join(", "));
  check("the hook is refused as a protected path", refused.includes("denied by protected_path"), refused.join(", "));

  const real = window.fetch;
  window.fetch = (u, o) =>
    decodeURIComponent(`${u}${o?.body ?? ""}`).includes("Remove the demo?")
      ? Promise.resolve(new Response(JSON.stringify("OK"), { status: 200, headers: { "Content-Type": "application/json" } }))
      : real(u, o);
  try {
    withText(".demo-banner button", "Remove demo").click();
    await until("the demo to go", () => !all(".session-row").some((r) => r.textContent.includes("Demo: your policy at work")), 8000);
    check("the demo removes itself", true);
  } finally {
    window.fetch = real;
  }
});

await step("a new session starts from an external default profile", async () => {
  await openPalette("New session");
  (await until("the entry", () => all(".palette-item").find((i) => i.querySelector(".palette-title")?.textContent === "New session"), 4000)).click();
  const start = await until("the new-session form", () => withText("button", "Start session"), 8000);
  const form = start.closest("form");
  await sleep(500);
  const errors = all(".banner.error").map((b) => b.textContent.trim());
  check("the form opens without an error", errors.length === 0, errors.join(" | "));
  const profile = all("label", form).find((l) => l.firstChild?.textContent?.trim() === "Profile")?.querySelector("select")?.selectedOptions?.[0]?.textContent ?? "";
  check("the form opens on the default profile", /OpenCode/i.test(profile), profile);
  // With a project chosen, the default agent can start, or the form says why not.
  const project = all("label", form).find((l) => l.firstChild?.textContent?.trim() === "Project")?.querySelector("select");
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(project, project.options[1].value);
  project.dispatchEvent(new Event("change", { bubbles: true }));
  const cannot = () => form.querySelector(".error-text")?.textContent ?? "";
  await soon("the default agent is ready, or the form says why not", () => !start.disabled || /cannot start/.test(cannot()), () => cannot() || "disabled without a reason", 8000);
  openSession("Work 30");
  await until("back in a session", () => activePane().querySelector(".session-titleline h2")?.textContent === "Work 30", 8000);
});

// With no project holding a backlog, the Board says so in two lines and offers to start a
// workflow, or to read how they work (GUI-016).
await step("an empty Board offers to start a workflow", async () => {
  named(".footer-links button", "Board").click();
  const page = await until("the Board", () => document.querySelector(".board-page"), 8000);
  check("an empty Board says there is no backlog and how one comes", page.textContent.includes("No project has a backlog yet.") && page.textContent.includes("A workflow turns a brief into those issues"), page.textContent.slice(0, 120));
  check("and offers Start a workflow and the help", !!withText("button", "Start a workflow…", page) && !!withText("button", "How workflows work", page));
  withText("button", "How workflows work", page).click();
  await until("the workflows help", () => document.querySelector(".help-page h1")?.textContent === "Workflows", 8000);
  check("the link opens the Workflows help", document.querySelector(".help-page h1")?.textContent === "Workflows");
  named(".footer-links button", "Board").click();
  withText("button", "Start a workflow…", await until("the Board again", () => document.querySelector(".board-page"), 8000)).click();
  const form = await until("the new-session form", () => withText("label", "Workflow")?.querySelector("select"), 8000);
  check("Start a workflow opens a new session with the workflow chosen", form.value === "plan-slice-afk", form.value);
  openSession("Work 30");
  await until("back in a session", () => activePane().querySelector(".session-titleline h2")?.textContent === "Work 30", 8000);
});

await step("a mark is two letters, and the user's own picture shows before them", async () => {
  // GUI-034: letters for every provider and agent, a vendor's as much as one of the user's
  // own (the app ships no logo and fetches none); a picture chosen in Settings drawn into a
  // PNG, even from an SVG with a script in it, shown on the sidebar's sessions, and taken
  // away again.
  document.querySelector(".settings-link").click();
  (await until("the Appearance page", () => withText(".settings-nav button", "Appearance"))).click();
  await until("Appearance", () => document.querySelector(".settings-page h2")?.textContent === "Appearance");
  const row = (name) => all(".source-marks li").find((li) => li.querySelector(".source-marks-name")?.textContent === name);
  const llama = await until("the llama.cpp server's row", () => row("llama.cpp server"), 8000);
  const claude = row("Claude Code");
  check(
    "llama.cpp's and Claude Code's marks are letters, with no logo to fetch",
    [llama, claude].every((r) => r && !r.querySelector(".source-mark img") && /^\S{1,2}$/.test(r.querySelector(".source-mark").textContent.trim())) && !all(".source-marks button").some((b) => /official logo/i.test(b.getAttribute("aria-label") ?? b.textContent)),
    [llama, claude].map((r) => r?.querySelector(".source-mark")?.outerHTML.slice(0, 80)).join(" | "),
  );
  const demo = row("Scripted demo");
  const mark = () => demo?.querySelector(".source-mark");
  check("the demo provider's mark is its letters", !!demo && !mark().querySelector("img") && /^\S{1,2}$/.test(mark().textContent.trim()), mark()?.outerHTML.slice(0, 120));
  // An SVG with a script in it: what is kept is a PNG, and nothing ran.
  const file = new File(['<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" onload="window.pwned=1"><script>window.pwned=1</script><rect width="40" height="40" fill="#e5533d"/></svg>'], "mine.svg", { type: "image/svg+xml" });
  named("button", "Choose a picture for Scripted demo", demo).click();
  const chooser = document.querySelector('.settings-page input[type="file"]');
  const files = new DataTransfer();
  files.items.add(file);
  chooser.files = files.files;
  chooser.dispatchEvent(new Event("change", { bubbles: true }));
  const picture = await until("the picture", () => mark()?.querySelector("img"), 5000).catch(() => null);
  check("a picture chosen shows in its mark, as a PNG, and its script did not run", !!picture && picture.src.startsWith("data:image/png;base64,") && window.pwned === undefined, `${picture?.src.slice(0, 30)} pwned ${window.pwned}`);
  const inSidebar = await until("the picture in the sidebar", () => all(".session-row .session-source .source-mark-picture img").length > 0, 8000).catch(() => false);
  check("the sidebar's sessions on it show the picture", !!inSidebar);
  named("button", "Remove the picture of Scripted demo", demo).click();
  await until("the letters again", () => !mark()?.querySelector("img"), 5000).catch(() => {});
  check("removing the picture brings the letters back", !mark()?.querySelector("img"), mark()?.outerHTML.slice(0, 120));
  await sleep(800);
  document.querySelector(".settings-nav .settings-back").click();
  await sleep(200);
});

// HRN-025: the subagents an agent starts by itself have sessions of their own. They have rows
// under its session while they work, what one asks is asked there and names it, only the agent
// writes to them, and the Helpers tab keeps them.
await step("an agent's own subagents show while they work", async () => {
  openSession("Own subagents");
  await until("Own subagents", () => activePane().querySelector(".session-titleline h2")?.textContent === "Own subagents");
  const says = (on, messageId, text) => ({ on, send: { sessionUpdate: "agent_message_chunk", messageId, content: { type: "text", text } } });
  const is = (sessionId, state, more = {}) => ({ send: { sessionUpdate: "subagent_update", sessionId, state, ...more } });
  const starts = (id, title) => is(id, { state: "running" }, { title, description: `The task: ${title}`, capabilities: { cancel: {} } });
  const ends = (id) => is(id, { state: "idle", stopReason: "end_turn" });
  const steps = [
    starts("sub-1", "Read the tests"),
    starts("sub-2", "Compare the prices"),
    says("sub-1", "a", "Reading them."),
    says("", "b", "Both are "),
    { beside: [{ on: "sub-2", do: "go" }, says("sub-2", "c", "Two differ."), ends("sub-2"), ends("sub-1"), says("", "d", "Both are done.")] },
    { after: 500 },
    says("", "b", "at work."),
  ];
  const box = await until("the message box", () => activePane().querySelector(".composer textarea"));
  box.focus();
  type(box, `SCRIPT ${JSON.stringify(steps)}`);
  await sleep(80);
  (await until("Send", () => { const b = activePane().querySelector(".composer-send"); return b && !b.disabled && b; })).click();
  const card = await until("the subagent's request", () => activePane().querySelector(".approval"), 20000);
  const rows = () => all(".subagents .session-child", withText(".session-row", "Own subagents")?.closest("li") ?? document);
  const names = () => rows().map((r) => r.querySelector(".session-title").textContent).join(", ");
  await soon("each has a row under the session", () => names() === "Read the tests, Compare the prices", names);
  check("the request names the one that asks", card.textContent.includes("Asked by the subagent Compare the prices"), card.textContent.slice(0, 200));
  const sentence = () => all(".msg-agent", activePane()).find((m) => m.textContent.includes("Both are at work."));
  await soon("the request does not cut what the agent was saying", () => sentence()?.compareDocumentPosition(activePane().querySelector(".approval")) & Node.DOCUMENT_POSITION_FOLLOWING, () => activePane().querySelector(".conversation").textContent.slice(-300));
  rows()[1]?.click();
  const bar = await until("its session", () => activePane().querySelector(".subagent-bar"), 8000);
  check("only the agent writes to it, and it can be stopped", !activePane().querySelector(".composer textarea") && !!named("button", "Stop this subagent", bar), bar.textContent);
  check("it says what the agent told it", withText(".msg-user", "From the agent that started this subagent", activePane())?.textContent.includes("The task: Compare the prices"), activePane().querySelector(".conversation").textContent.slice(0, 200));
  withText("button", "Open the session that started it", bar).click();
  await until("the session again", () => activePane().querySelector(".session-titleline h2")?.textContent === "Own subagents", 8000);
  const before = endedTurns(activePane());
  (await until("the request again", () => activePane().querySelector(".approval-buttons button.primary"), 8000)).click();
  await until("the turn to end", () => endedTurns(activePane()) > before, 15000);
  await soon("their rows leave once they are done", () => rows().length === 0, names, 8000);
  (await until("the Helpers tab", () => document.querySelector(".panel-tabs .tab-helpers"))).click();
  const kept = () => all(".helper-row").map((r) => r.textContent);
  await soon("the Helpers tab keeps them", () => kept().length === 2 && kept().every((r) => r.includes("Done")), () => kept().join(" | "));
});

// sendIn opens a session, sends it a message and gives its pane.
const sendIn = async (title, text) => {
  openSession(title);
  await until(title, () => activePane().querySelector(".session-titleline h2")?.textContent === title);
  const pane = activePane();
  const box = await until("the message box", () => pane.querySelector(".composer textarea"));
  box.focus();
  type(box, text);
  await sleep(80);
  (await until("Send", () => { const b = pane.querySelector(".composer-send"); return b && !b.disabled && b; })).click();
  return pane;
};

// HRN-026: what an agent goes on to do by itself once its turn is over is a turn of its own. The
// session shows as working, the conversation says who began it, and Stop stops it.
await step("what an agent goes on to do by itself shows and can be stopped", async () => {
  const says = (text) => ({ send: { sessionUpdate: "agent_message_chunk", content: { type: "text", text } } });
  const steps = [
    { state: "running" }, says("The tests run."), { answer: "end_turn" }, { state: "idle" },
    { after: 2500 },
    { state: "running" }, says("I look at what they say."), { stopped: true }, { state: "idle" },
  ];
  const pane = await sendIn("Goes on by itself", `SCRIPT ${JSON.stringify(steps)}`);
  const row = () => withText(".session-row", "Goes on by itself");
  const works = () => !!pane.querySelector(".composer-stop") && !!row().querySelector(".status-running");
  const seen = () => `${endedTurns(pane)} turns ended, Stop ${!!pane.querySelector(".composer-stop")}, ${row().querySelector(".status-dot")?.className}: ${pane.querySelector(".conversation").textContent.slice(-200)}`;
  await soon("its turn ends", () => endedTurns(pane) === 1 && !works(), seen, 20000);
  await soon("it shows as working again, with Stop", works, seen, 8000);
  check("the conversation says that the agent went on by itself", !!withText(".conversation *", "The agent went on by itself.", pane), seen());
  pane.querySelector(".composer-stop")?.click();
  await soon("Stop stops it", () => endedTurns(pane) === 2 && !works(), seen, 8000);
});

// HRN-022: an agent that is not signed in asks for it in red, with a button. Once the user
// signed it in there, no session on that agent asks any more, and the next message is taken.
await step("an agent signed in from one session asks for it in none", async () => {
  const [first, second] = ["Signs in later", "Signs in too"];
  const failed = (title) => !!withText(".session-row", title).querySelector(".status-error");
  const asks = (pane) => pane.querySelector(".banner.error button");
  const other = await sendIn(second, "hello");
  await soon("the agent asks to be signed in", () => asks(other) && failed(second), () => other.querySelector(".conversation").textContent.slice(-300), 10000);
  const pane = await sendIn(first, "hello");
  const seen = () => `${failed(first)}, ${failed(second)}: ${pane.querySelector(".conversation").textContent.slice(-300)}`;
  await soon("so it does in another session", () => asks(pane) && failed(first), seen, 10000);
  asks(pane)?.click();
  await soon("signed in, neither is in error", () => !asks(pane) && !failed(first) && !failed(second), seen, 15000);
  check("the conversation says so quietly", ["The agent was not signed in.", "Signed in to Agent that signs in. Send your message again."].every((line) => withText(".turn-end:not(.turn-end-warn)", line, pane)), seen());
  const steps = [{ send: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Here I am." } } }, { answer: "end_turn" }];
  await sendIn(first, `SCRIPT ${JSON.stringify(steps)}`);
  await soon("the next message is answered", () => withText(".conversation *", "Here I am.", pane) && endedTurns(pane) === 2 && !asks(pane), seen, 10000);
});

await step("every control has a name", async () => {
  const unnamed = [];
  for (const e of all("button, a[href], summary, [role=tab], [role=menuitem]")) {
    if (!e.getClientRects().length || e.closest("[aria-hidden=true]")) continue;
    if (!(e.getAttribute("aria-label") || e.getAttribute("aria-labelledby") || e.textContent.trim())) unnamed.push(e.outerHTML.slice(0, 120));
  }
  check("every control has an accessible name", unnamed.length === 0, unnamed.join(" | "));
});

return results;
