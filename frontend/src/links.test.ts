import { test } from "node:test";
import assert from "node:assert/strict";
import { guardEvent, guardLinks, type PageEvent } from "./links.ts";

// An element that matches the selectors it is given, standing in for the DOM's closest().
const element = (matches: Record<string, string | null>) => ({
  closest(selector: string) {
    for (const [part, href] of Object.entries(matches)) {
      if (selector.split(",").some((s) => s.trim().startsWith(part))) return { getAttribute: (name: string) => (name === "href" ? href : null) };
    }
    return null;
  },
});
const onLink = (href: string) => element({ "a[href]": href });
const plain = element({});

const event = (type: string, target: PageEvent["target"], more: Partial<PageEvent> = {}) => {
  const e = {
    type,
    target,
    defaultPrevented: false,
    preventDefault() {
      e.defaultPrevented = true;
    },
    ...more,
  };
  return e as PageEvent & { defaultPrevented: boolean };
};

const run = (e: PageEvent) => {
  const opened: string[] = [];
  guardEvent(e, (url) => opened.push(url));
  return opened;
};

// Issue 119: a middle click on an agent's link loaded it in the app's own view.
test("a middle click on a link opens it as a click does, and the view stays", () => {
  const e = event("auxclick", onLink("https://example.com/a"), { button: 1 });
  assert.deepEqual(run(e), ["https://example.com/a"]);
  assert.ok(e.defaultPrevented);
});

test("a middle click on a link to anything but the web opens nothing, and the view stays", () => {
  for (const href of ["javascript:alert(1)", "file:///etc/passwd", "wails://localhost/", "/settings", ""]) {
    const e = event("auxclick", onLink(href), { button: 1 });
    assert.deepEqual(run(e), [], href);
    assert.ok(e.defaultPrevented, href);
  }
});

test("other buttons, and clicks away from links, are left alone", () => {
  for (const e of [event("auxclick", onLink("https://example.com/"), { button: 2 }), event("auxclick", plain, { button: 1 }), event("auxclick", null, { button: 1 }), event("auxclick", {}, { button: 1 })]) {
    assert.deepEqual(run(e), []);
    assert.ok(!e.defaultPrevented);
  }
});

test("a middle click a handler already took is its own", () => {
  const e = event("auxclick", onLink("https://example.com/"), { button: 1, defaultPrevented: true });
  assert.deepEqual(run(e), []);
});

// Issue 119: a link dropped on the window loaded in it.
test("a link dropped where nothing takes it is refused", () => {
  for (const type of ["dragover", "drop"]) {
    const dataTransfer = { types: ["text/uri-list", "text/plain"], dropEffect: "copy" };
    const e = event(type, plain, { dataTransfer });
    assert.deepEqual(run(e), []);
    assert.ok(e.defaultPrevented, type);
    assert.equal(dataTransfer.dropEffect, "none", type);
  }
});

test("a drop into a text field, of files, or one a part of the page took, is left alone", () => {
  for (const [what, e] of [
    ["the message box", event("drop", element({ textarea: null }), { dataTransfer: { types: ["text/uri-list"], dropEffect: "copy" } })],
    ["a field", event("dragover", element({ input: null }), { dataTransfer: { types: ["text/plain"], dropEffect: "copy" } })],
    ["an editable element", event("drop", element({ "[contenteditable]": null }), { dataTransfer: { types: ["text/plain"], dropEffect: "copy" } })],
    ["files", event("drop", plain, { dataTransfer: { types: ["Files"], dropEffect: "copy" } })],
    ["a pane moved", event("drop", plain, { defaultPrevented: true, dataTransfer: { types: ["application/x-freeloop-pane"], dropEffect: "move" } })],
  ] as const) {
    const prevented = e.defaultPrevented;
    const effect = e.dataTransfer?.dropEffect;
    run(e);
    assert.equal(e.defaultPrevented, prevented, what);
    assert.equal(e.dataTransfer?.dropEffect, effect, what);
  }
});

test("the guard listens for each of them on the document", () => {
  const heard: string[] = [];
  const opened: string[] = [];
  const listeners = new Map<string, (e: PageEvent) => void>();
  guardLinks({ addEventListener: (type, listener) => (heard.push(type), listeners.set(type, listener)) }, (url) => opened.push(url));
  assert.deepEqual(heard.sort(), ["auxclick", "dragover", "drop"]);
  listeners.get("auxclick")!(event("auxclick", onLink("http://127.0.0.1:3000/"), { button: 1 }));
  assert.deepEqual(opened, ["http://127.0.0.1:3000/"]);
});
