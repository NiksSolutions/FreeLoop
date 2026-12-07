// A link in the window opens in the user's browser however it is activated, and nothing
// takes the window itself to another page (issue 119). Each link's onClick opens it
// (host.ts), and Enter on a link and a click with a modifier are clicks too. A middle
// click is not: it fires auxclick, and the web view's own answer to that is to load the
// link in the app's own view (WebKit, tried on a Mac) or in a window of the app's
// (WebView2). A link dropped on the window loads in it as well, unless the page takes
// the drop. The platform layer refuses such a load on a Mac and on Linux too
// (internal/platform/darwin/navigation.go, internal/platform/linux/webview.go); on
// Windows, whose web view Wails 3.0.0 hands to no one, this is all there is.
import { safeHref } from "./markdown.ts";

type Found = { getAttribute(name: string): string | null } | null;

// PageEvent is the part of a DOM event read here, so the tests need no DOM.
export interface PageEvent {
  type: string;
  button?: number;
  target: EventTarget | { closest?(selector: string): Found } | null;
  defaultPrevented: boolean;
  dataTransfer?: { types: readonly string[]; dropEffect: string } | null;
  preventDefault(): void;
}

type Target = { closest(selector: string): Found };

// elementOf is the element an event happened on, or null for anything else.
const elementOf = (target: PageEvent["target"]): Target | null => {
  const el = target as Partial<Target> | null;
  return typeof el?.closest === "function" ? (el as Target) : null;
};

// guardEvent takes a middle click on a link, opening the link as a click does, and a
// drop that nothing on the page took, unless it is text dropped in a text field or
// files, whose drop Wails and the message box handle.
export function guardEvent(e: PageEvent, open: (url: string) => void): void {
  if (e.defaultPrevented) return;
  switch (e.type) {
    case "auxclick": {
      const link = e.button === 1 ? elementOf(e.target)?.closest("a[href]") : null;
      if (!link) return;
      e.preventDefault();
      const href = safeHref(link.getAttribute("href") ?? "");
      if (href) open(href);
      return;
    }
    case "dragover":
    case "drop":
      if (e.dataTransfer?.types.includes("Files") || elementOf(e.target)?.closest("input, textarea, [contenteditable]:not([contenteditable=false])")) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
  }
}

// guardLinks listens on the page's document, after every element's own handlers.
export function guardLinks(doc: { addEventListener(type: string, listener: (e: PageEvent) => void): void }, open: (url: string) => void): void {
  for (const type of ["auxclick", "dragover", "drop"]) doc.addEventListener(type, (e) => guardEvent(e, open));
}
