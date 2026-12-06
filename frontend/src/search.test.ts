import { test } from "node:test";
import assert from "node:assert/strict";
import { foundFor, hitLabel, itemForSeq, newestSearch, searchText, snippetParts, type Found } from "./search.ts";
import { setLanguage } from "./i18n.ts";

test("the box searches transcripts for its words, without its tags, one space between (issue 118)", () => {
  assert.equal(searchText("auth #backend"), "auth");
  assert.equal(searchText("#backend auth"), "auth");
  assert.equal(searchText("foo  bar"), "foo bar");
  assert.equal(searchText("  foo\tbar "), "foo bar");
  // Too short to search, or tags only: nothing.
  assert.equal(searchText("a"), "");
  assert.equal(searchText("a #bug"), "");
  assert.equal(searchText("#bug"), "");
  assert.equal(searchText(""), "");
});

test("what was found shows for the query it was asked for, however it is spelled (issue 118)", () => {
  const found = { query: "auth", results: ["hit"] };
  assert.deepEqual(foundFor(found, "auth"), ["hit"]);
  assert.deepEqual(foundFor(found, "auth #backend"), ["hit"]);
  assert.deepEqual(foundFor(found, "auth "), ["hit"]);
  assert.deepEqual(foundFor({ query: "foo bar", results: ["hit"] }, "foo  bar"), ["hit"]);
  // Found for another query, or for none.
  assert.deepEqual(foundFor(found, "authx"), []);
  assert.deepEqual(foundFor(found, "a"), []);
  assert.deepEqual(foundFor(null, "auth"), []);
});

test("only the newest search's reply is shown, in whatever order the replies come (issue 118)", async () => {
  const waiting = new Map<string, { resolve: (r: string[]) => void; reject: (e: Error) => void }>();
  const shown: (Found<string[]> | null)[] = [];
  const failed: unknown[] = [];
  const search = newestSearch(
    (text: string) => new Promise<string[]>((resolve, reject) => waiting.set(text, { resolve, reject })),
    (f) => shown.push(f),
    (err) => failed.push(err),
  );
  const settle = () => new Promise((r) => setTimeout(r, 0));
  search("ab");
  search("abc");
  waiting.get("abc")!.resolve(["in abc"]);
  await settle();
  // The reply for "ab" comes after "abc" was asked: dropped.
  waiting.get("ab")!.resolve(["in ab"]);
  await settle();
  assert.deepEqual(shown, [{ query: "abc", results: ["in abc"] }]);
  // In order, the newest is shown too.
  search("abcd");
  waiting.get("abcd")!.resolve(["in abcd"]);
  await settle();
  assert.deepEqual(shown.at(-1), { query: "abcd", results: ["in abcd"] });
  // An emptied box shows nothing, and a reply still on its way is dropped, a failure too.
  search("abcde");
  search("xyz");
  search("");
  waiting.get("abcde")!.resolve(["late"]);
  waiting.get("xyz")!.reject(new Error("late"));
  await settle();
  assert.deepEqual(shown.at(-1), null);
  assert.deepEqual(failed, []);
  // The newest search's failure is said.
  search("broken");
  waiting.get("broken")!.reject(new Error("no index"));
  await settle();
  assert.equal(failed.length, 1);
});

test("snippetParts marks matches and folds whitespace", () => {
  assert.deepEqual(snippetParts("…panic: \x02send on closed\x03 channel\n\nin \x02reaper\x03"), [
    { text: "…panic: ", mark: false },
    { text: "send on closed", mark: true },
    { text: " channel in ", mark: false },
    { text: "reaper", mark: true },
  ]);
  assert.deepEqual(snippetParts("<b>not markup</b>"), [{ text: "<b>not markup</b>", mark: false }]);
  assert.deepEqual(snippetParts(""), []);
});

test("itemForSeq finds the item a hit starts at, or the one before", () => {
  const items = [{ key: "3" }, { key: "7" }, { key: "12" }];
  assert.equal(itemForSeq(items, 7), "7");
  assert.equal(itemForSeq(items, 9), "7");
  assert.equal(itemForSeq(items, 40), "12");
  assert.equal(itemForSeq(items, 1), null);
});

test("a hit says where it was found, in the language in force (GUI-048)", () => {
  assert.equal(hitLabel("user"), "You");
  assert.equal(hitLabel("thought"), "Thinking");
  // A kind the app has no word for is shown as the engine gave it.
  assert.equal(hitLabel("other"), "other");
  setLanguage("de");
  assert.equal(hitLabel("thought"), "Gedanken");
  assert.equal(hitLabel("summary"), "Zusammenfassung");
  setLanguage("nl");
  assert.equal(hitLabel("tool"), "Hulpprogramma");
  setLanguage("en");
});
