// The app's look as one text, for the tests that read it: app.css and the parts it
// imports, in their order, as the build puts them together. The tests give it their
// way of reading a file, so this needs nothing of Node's.
export function appCss(read: (url: URL) => string): string {
  const index = read(new URL("./app.css", import.meta.url));
  return index.replace(/@import "(\.\/styles\/[^"]+)";/g, (_: string, path: string) => read(new URL(path, import.meta.url)));
}
