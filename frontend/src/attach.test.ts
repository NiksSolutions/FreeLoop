import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { test } from "node:test";
import { addCopied, addText, droppedHere, fileSize, isPicture, MAX_FILE_BYTES, MAX_FILES, pathsComeNatively, textOf } from "./attach.ts";
import { setLanguage } from "./i18n.ts";
import { appCss } from "./appCss.ts";

const bytes = (s: string) => new TextEncoder().encode(s);

test("pictures are the types the model takes; other images are files", () => {
  assert.ok(isPicture("image/png"));
  assert.ok(!isPicture("image/svg+xml"));
  assert.ok(!isPicture("application/pdf"));
});

test("only text reads as text", () => {
  assert.equal(textOf(bytes("héllo")), "héllo");
  assert.equal(textOf(new Uint8Array([0x25, 0x50, 0x00])), null);
  assert.equal(textOf(new Uint8Array([0xff, 0xfe, 0x41])), null);
});

test("a file is added, replaces one of its name, and is refused with a reason", () => {
  let r = addText([], "a.md", bytes("one"));
  assert.deepEqual(r.list, [{ name: "a.md", text: "one" }]);
  r = addText(r.list, "a.md", bytes("two"));
  assert.deepEqual(r.list, [{ name: "a.md", text: "two" }]);

  const binary = addText(r.list, "a.pdf", new Uint8Array([0, 1, 2]));
  assert.equal(binary.list, r.list);
  assert.match(binary.error ?? "", /a\.pdf is not text/);
  const big = addText([], "big.log", new Uint8Array(MAX_FILE_BYTES + 1).fill(97));
  assert.match(big.error ?? "", /larger than 256 KB/);
  const many = Array.from({ length: MAX_FILES }, (_, i) => ({ name: `f${i}`, text: "x" }));
  assert.match(addText(many, "one-more", bytes("x")).error ?? "", /at most/);
  const full = Array.from({ length: 5 }, (_, i) => ({ name: `f${i}`, text: "x".repeat(MAX_FILE_BYTES) }));
  assert.match(addText(full, "last", bytes("x")).error ?? "", /1 MB/);
});

// GUI-048: the reason a file is refused is in the language set.
test("a refused file says why in the language set", () => {
  setLanguage("de");
  assert.equal(
    addText([], "a.pdf", new Uint8Array([0, 1, 2])).error,
    "a.pdf ist weder Text noch ein Bild und kann daher nicht eingefügt werden. Besser auf die Sitzung ziehen oder „Dateien anhängen“ nehmen: So wird sie ins Projekt kopiert.",
  );
  const many = Array.from({ length: MAX_FILES }, (_, i) => ({ name: `f${i}`, text: "x" }));
  assert.equal(addText(many, "one-more", bytes("x")).error, "Eine Nachricht fasst höchstens 20 Dateien.");
  setLanguage("en");
  assert.equal(addText(many, "one-more", bytes("x")).error, "A message takes at most 20 files.");
  assert.equal(addText([], "big.log", new Uint8Array(MAX_FILE_BYTES + 1).fill(97)).error, "big.log is larger than 256 KB, too large to paste. Drop it on the session or use Attach files: either copies it into the project.");
});

// A pasted picture once landed at the far edge of a wide window: its own margin
// rule replaced the auto side margins that keep the composer's children in line.
test("what shows above the message box stays in the composer's column", () => {
  const css = appCss((url) => readFileSync(url, "utf8"));
  for (const name of ["picture-strip", "attachments", "todo-list"]) {
    const rule = new RegExp(`^\\.${name} \\{([^}]*)\\}`, "m").exec(css);
    assert.ok(rule, name);
    assert.doesNotMatch(rule[1], /^\s*margin(-left|-right|-inline)?:/m, name);
  }
});

// SES-019: files dropped on a session or chosen with Attach come by their paths, and
// the engine copies one too large or not text into the project; the message names it.
test("a copied file is listed once, within the files a message takes", () => {
  const f = { name: "export.csv", path: ".freeloop-attachments/export.csv", bytes: 12 << 20 };
  let r = addCopied([], [], f);
  assert.deepEqual(r.list, [f]);
  r = addCopied(r.list, [], { ...f });
  assert.equal(r.list.length, 1);
  const texts = Array.from({ length: MAX_FILES }, (_, i) => ({ name: `f${i}`, text: "x" }));
  assert.match(addCopied([], texts, f).error ?? "", /at most 20/);
  // Text files count the copies too.
  const copies = Array.from({ length: MAX_FILES }, (_, i) => ({ ...f, path: `.freeloop-attachments/${i}` }));
  assert.match(addText([], "a.md", bytes("x"), copies.length).error ?? "", /at most 20/);
});

test("a file's size reads in the language set", () => {
  setLanguage("en");
  assert.equal(fileSize(12.5 * (1 << 20)), "12.5 MB");
  assert.equal(fileSize(800 << 10), "800 kB");
  assert.equal(fileSize(10), "1 kB");
  setLanguage("de");
  assert.equal(fileSize(12.5 * (1 << 20)), "12,5 MB");
  setLanguage("en");
});

test("a drop on this session's pane is this session's", () => {
  assert.ok(droppedHere({ files: ["/a"], target: "session", sessionId: "s1" }, "s1"));
  assert.ok(!droppedHere({ files: ["/a"], target: "session", sessionId: "s2" }, "s1"));
  assert.ok(!droppedHere({ files: ["/a"], target: "skills", sessionId: "" }, "s1"));
  assert.ok(!droppedHere({ files: [], target: "session", sessionId: "s1" }, "s1"));
  assert.ok(!droppedHere(null, "s1"));
});

// On Windows the page gets a drop's files and the app its paths; the page leaves them
// to the app, or each would be attached twice.
test("where the app gets a drop's paths, the page leaves the files to it", () => {
  const webview = { chrome: { webview: { postMessageWithAdditionalObjects: () => {} } } };
  assert.ok(pathsComeNatively(webview));
  assert.ok(!pathsComeNatively({}));
  assert.ok(!pathsComeNatively({ ...webview, _wails: { flags: { enableFileDrop: false } } }));
});
