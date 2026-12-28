// A session's own window (GUI-015) loads the page with the session in its address, and
// shows that session without the sidebar. A fork made there came up with no conversation
// (issue 157): the window went on holding the first session's alone. Run after scenario.js,
// on the same app.
const title = () => document.querySelector(".session-header h2")?.textContent ?? "";
const items = () => document.querySelectorAll(".conversation [data-item]").length;

await step("a session's own window", async () => {
  await until("the session, in English", () => document.documentElement.lang === "en" && title() === "Check long" && items() > 3, 20000);
  check("a session's own window shows its conversation, and no sidebar", !document.querySelector(".sidebar"));
  (await until("a message to fork from", () => all('button[aria-label="Fork from here"]').at(-1), 5000)).click();
  await until("the fork", () => title().includes("(fork)"), 10000);
  await soon("a fork made there shows its conversation", () => items() > 3, () => `${items()} items: ${document.querySelector(".conversation")?.textContent.slice(0, 80)}`, 8000);
});
return results;
