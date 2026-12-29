// The help pages' screenshots (GUI-047), taken by scripts/helpshots.sh once in each
// language. It finds its way by the help pages' own buttons and by classes, never by
// words, so the same steps run in every language. Each picture is named for what it
// shows; the help pages say where they go.

// The help topics in their order (src/help.ts); the steps open screens with their buttons.
const SLUGS = ["getting-started", "sessions", "agents-and-profiles", "permissions", "providers", "skills-and-mcp", "environments", "token-optimizers", "workflows", "usage-and-budgets", "appearance", "keyboard", "voice-input", "phone", "privacy", "troubleshooting"];
// The window's dialogs would answer no, as in a packaged app no one is there to click.
window.confirm = () => true;
const settle = () => sleep(700);
const box = (el) => {
  const r = el.getBoundingClientRect();
  return { x: r.left, y: r.top, w: r.width, h: r.height };
};

// shot saves the part of the window in r, which a picture never runs past.
const shot = async (name, r, pad = 0) => {
  document.activeElement?.blur?.();
  await settle();
  const x = Math.max(0, r.x - pad);
  const y = Math.max(0, r.y - pad);
  const w = Math.min(window.innerWidth - x, r.w + 2 * pad);
  const h = Math.min(window.innerHeight - y, r.h + 2 * pad);
  await window.webkit.messageHandlers.shot.postMessage({ name, rect: [x, y, w, h] });
  check(`the picture ${name}`, true, `${Math.round(w)} × ${Math.round(h)}`);
};
const of = async (name, el, pad = 0) => {
  if (!el) throw new Error(`nothing to picture for ${name}`);
  const r = el.getBoundingClientRect();
  if (r.top < 0 || r.bottom > window.innerHeight) {
    el.scrollIntoView({ block: "start" });
    await sleep(300);
  }
  return shot(name, box(el), pad);
};
// The area of el down to the end of what it shows, so a short screen leaves no empty space.
const filledBox = (el) => {
  const r = box(el);
  const bottom = Math.max(...all("*", el).map((e) => e.getBoundingClientRect().bottom).filter((b) => b <= r.y + r.h));
  r.h = Math.min(r.h, bottom - r.y + 24);
  return r;
};
const filled = (name) => shot(name, filledBox(document.querySelector("main.main")));
// The settings page on screen, without the settings list beside it, down to stop if given.
const page = (name, stop) => {
  const r = filledBox(document.querySelector(".settings-content"));
  if (stop) r.h = Math.min(r.h, stop.getBoundingClientRect().top - r.y);
  return shot(name, r);
};

// place opens what a help topic's nth button opens.
const place = async (slug, n = 0) => {
  document.querySelector(".footer-help").click();
  const topics = await until("the help topics", () => {
    const t = all(".help-nav .help-topic");
    return t.length === SLUGS.length && t;
  });
  topics[SLUGS.indexOf(slug)].click();
  await sleep(150);
  (await until("the topic's buttons", () => all(".help-opens button")[n])).click();
  await settle();
};

await until("the sessions", () => withText(".session-row", shotTitles.login));

await step("the board", async () => {
  await place("sessions", 1);
  // Its projects trusted, so their backlogs show (WFL-004).
  for (let lane; (lane = document.querySelector(".board-lane-untrusted button.primary")); ) {
    lane.click();
    await sleep(400);
  }
  await until("the backlog", () => !document.querySelector(".board-lane-untrusted"), 10000);
  await of("board", document.querySelector("main.main"));
});

await step("settings pages", async () => {
  for (const [slug, n, name] of [
    ["agents-and-profiles", 0, "profiles"],
    ["permissions", 0, "policy"],
    ["permissions", 1, "permission-settings"],
    ["skills-and-mcp", 0, "skills"],
    ["environments", 0, "environments"],
    ["token-optimizers", 0, "optimizers"],
    ["workflows", 0, "workflows"],
    ["usage-and-budgets", 1, "budgets"],
    ["appearance", 0, "appearance"],
    ["keyboard", 0, "keyboard"],
    ["privacy", 0, "network"],
  ]) {
    await place(slug, n);
    await page(name);
  }
  // Up to what the computer's own Tailscale says, which is no reader's.
  await place("phone", 0);
  await page("phone", all(".settings-content .card")[1]);
  // The report alone: the build's own commit is above it.
  await place("troubleshooting", 0);
  await of("report", all(".settings-content .card").at(-1));
  await place("skills-and-mcp", 1);
  const suggested = document.querySelector(".mcp-suggestions");
  await page("mcp", suggested?.previousElementSibling?.previousElementSibling);
});

await step("providers", async () => {
  await place("providers", 0);
  // The form alone: the list would show the scripted agent's provider as what it is.
  (await until("Add provider", () => all(".settings-content button.primary").at(-1))).click();
  await of("add-provider", await until("the form", () => document.querySelector(".settings-content form.card")), 12);
});

await step("screens", async () => {
  await place("sessions", 0);
  await of("new-session", document.querySelector("main.main form") ?? document.querySelector("main.main"), 12);
  await place("workflows", 2);
  await filled("attention");
  await place("usage-and-budgets", 0);
  await of("usage", document.querySelector("main.main"));
});

await step("a session", async () => {
  openSession(shotTitles.login);
  await until("the conversation", () => document.querySelector(".session-header h2")?.textContent === shotTitles.login);
  const waiting = await until("its request", () => document.querySelector(".tool.tool-waiting"), 15000);
  await shot("session", { x: 0, y: 0, w: window.innerWidth, h: window.innerHeight });
  await of("approval", waiting, 10);
});

await step("the palette", async () => {
  await openPalette("");
  await of("palette", document.querySelector(".palette"));
  // A click beside it closes it, as a click on the backdrop does.
  document.querySelector(".palette-backdrop").dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
  await until("the palette to close", () => !document.querySelector(".palette"), 4000);
});

// The project's check (HRN-024), set in the new-session form; then the login page's
// session is let go on: its page fails the check, goes back to the agent and passes.
await step("a check", async () => {
  await place("sessions", 0);
  const form = await until("the form", () => document.querySelector("main.main form"));
  const project = all("select", form).find((s) => [...s.options].some((o) => o.value.endsWith("/webshop")));
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(project, [...project.options].find((o) => o.value.endsWith("/webshop")).value);
  project.dispatchEvent(new Event("change", { bubbles: true }));
  (await until("its check", () => form.querySelector(".project-check button.link"))).click();
  const command = await until("the command", () => form.querySelector(".project-check input"));
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(command, "make test");
  command.dispatchEvent(new Event("input", { bubbles: true }));
  await sleep(100);
  form.querySelector(".project-check button.primary").click();
  await until("the check set", () => form.querySelector(".project-check p code")?.textContent === "make test");
  openSession(shotTitles.login);
  await until("the conversation", () => document.querySelector(".session-header h2")?.textContent === shotTitles.login);
  await until("the check to pass", () => {
    document.querySelector(".approval-buttons button.primary")?.click();
    return document.querySelector(".check-card.check-passed");
  }, 60000);
  const [failed, passed] = [document.querySelector(".check-card.check-failed"), document.querySelector(".check-card.check-passed")];
  failed.style.scrollMarginTop = "12px"; // Room for the picture's margin where a long text lets it scroll to the top.
  failed.scrollIntoView({ block: "start" });
  await settle();
  const from = box(failed);
  await shot("check", { ...from, h: box(passed).y + box(passed).h - from.y }, 12);
});

await step("the demo", async () => {
  await place("getting-started", 0);
  await until("its first request", () => document.querySelector(".approval-buttons"), 30000);
  await of("demo", document.querySelector("main.main"));
});

return results;
