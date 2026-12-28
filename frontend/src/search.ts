// Full-text search results (SES-007): the engine wraps matches in snippets
// with control characters, which become marked text here, never markup.
import { t, type PlainKey } from "./i18n.ts";
import { parseQuery } from "./filters.ts";

export const SNIPPET_OPEN = "\x02";
export const SNIPPET_CLOSE = "\x03";

// What a search found, by the text it was asked for.
export type Found<R> = { query: string; results: R };

// searchText is what the sidebar's box searches every transcript for: its words without
// the #tags, which filter the list, one space between; "" for less than two characters.
export function searchText(query: string): string {
  const { text } = parseQuery(query);
  return text.length < 2 ? "" : text;
}

// foundFor returns the results to show for the box's query: those found for its text,
// however it is spelled, with a tag or a space more (issue 118).
export function foundFor<R>(found: Found<R[]> | null, query: string): R[] {
  const text = searchText(query);
  return found && text && found.query === text ? found.results : [];
}

// newestSearch returns what searches for a text, "" for none, and shows what the newest
// search found. Replies come back in any order: one for "ab" that comes after "abc" was
// asked replaces nothing, nor does one that comes after the box was emptied.
export function newestSearch<R>(search: (text: string) => Promise<R>, show: (found: Found<R> | null) => void, report: (err: unknown) => void): (text: string) => void {
  let asked = 0;
  return (text) => {
    const n = ++asked;
    if (!text) return show(null);
    search(text).then(
      (results) => {
        if (n === asked) show({ query: text, results });
      },
      (err) => {
        if (n === asked) report(err);
      },
    );
  };
}

export interface SnippetPart {
  text: string;
  mark: boolean;
}

// snippetParts splits a snippet into plain and matched runs; newlines and
// runs of spaces fold into one space.
export function snippetParts(snippet: string): SnippetPart[] {
  const parts: SnippetPart[] = [];
  let mark = false;
  let text = "";
  const flush = () => {
    if (text) parts.push({ text: text.replace(/\s+/g, " "), mark });
    text = "";
  };
  for (const ch of snippet) {
    if (ch === SNIPPET_OPEN || ch === SNIPPET_CLOSE) {
      flush();
      mark = ch === SNIPPET_OPEN;
    } else {
      text += ch;
    }
  }
  flush();
  return parts;
}

// itemForSeq returns the key of the conversation item a hit points at: the
// item that starts at seq, or else the last one starting before it.
export function itemForSeq(items: readonly { key: string }[], seq: number): string | null {
  let best: string | null = null;
  for (const it of items) {
    const k = Number(it.key);
    if (k === seq) return it.key;
    if (k < seq) best = it.key;
  }
  return best;
}

// Where a hit was found, by its kind.
const HIT_LABEL: Record<string, PlainKey> = {
  user: "search.hit.user",
  agent: "search.hit.agent",
  thought: "search.hit.thought",
  tool: "search.hit.tool",
  summary: "search.hit.summary",
};

// hitLabel names where a hit was found, in the language in force; a kind the app has
// no word for is shown as the engine gave it.
export function hitLabel(kind: string): string {
  return Object.hasOwn(HIT_LABEL, kind) ? t(HIT_LABEL[kind]) : kind;
}

// hasWords says whether a text holds every word of a query, whatever the case.
export function hasWords(text: string, query: string): boolean {
  const hay = text.toLowerCase();
  return query.toLowerCase().split(/\s+/).every((word) => hay.includes(word));
}
