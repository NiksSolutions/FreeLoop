// Suggested MCP servers (MCP-010): a short list built into the app, so nothing is
// fetched until the user adds one. Adding one opens the usual form filled in, and the
// server runs only once saved and approved, as any other. Remote servers run at their
// vendor and sign in with OAuth or a token; a local one runs on this computer with the
// user's rights, pinned to one version. Addresses and versions were checked against
// each vendor's documentation and npm on 2026-11-08; keep them that way when changing
// one. No server that reads files directly is suggested: it would go around the
// protected paths the agent's own file tools keep to. The descriptions are the app's own
// words, held as catalogue keys and translated where they show (GUI-048); names, header
// names and addresses are shown as given.
import { visibleCommand } from "./a11y.ts";
import { t, type PlainKey } from "./i18n.ts";

// AUTH_HEADER is the header a token goes in: a protocol value, never translated.
export const AUTH_HEADER = "Authorization";

export interface McpSuggestion {
  id: string;
  name: string;
  // What it is for, in a line.
  description: PlainKey;
  // Where it runs and what it can reach, said plainly.
  reach: PlainKey;
  transport: "http" | "stdio";
  url?: string;
  command?: string;
  args?: string[];
  // A header holding a secret, filled in before saving; it goes to the keyring.
  secretHeader?: { name: string; hint: PlainKey };
  // How it signs in: OAuth in the browser, a token in a header, or not at all.
  signIn: "oauth" | "token" | "none";
  docs: string;
}

export const MCP_SUGGESTIONS: McpSuggestion[] = [
  {
    id: "github",
    name: "GitHub",
    description: "mcp.suggest.github.description",
    reach: "mcp.suggest.github.reach",
    transport: "http",
    url: "https://api.githubcopilot.com/mcp/",
    secretHeader: { name: AUTH_HEADER, hint: "mcp.suggest.github.hint" },
    signIn: "token",
    docs: "https://github.com/github/github-mcp-server",
  },
  {
    id: "linear",
    name: "Linear",
    description: "mcp.suggest.linear.description",
    reach: "mcp.suggest.linear.reach",
    transport: "http",
    url: "https://mcp.linear.app/mcp",
    signIn: "oauth",
    docs: "https://linear.app/docs/mcp",
  },
  // Atlassian's own remote server, for Jira and Confluence in the cloud (address checked
  // against Atlassian's documentation on 2026-12-07).
  {
    id: "jira",
    name: "Jira",
    description: "mcp.suggest.jira.description",
    reach: "mcp.suggest.jira.reach",
    transport: "http",
    url: "https://mcp.atlassian.com/v2/mcp",
    signIn: "oauth",
    docs: "https://support.atlassian.com/atlassian-rovo-mcp-server/docs/getting-started-with-the-atlassian-remote-mcp-server/",
  },
  {
    id: "sentry",
    name: "Sentry",
    description: "mcp.suggest.sentry.description",
    reach: "mcp.suggest.sentry.reach",
    transport: "http",
    url: "https://mcp.sentry.dev/mcp",
    signIn: "oauth",
    docs: "https://docs.sentry.io/ai/mcp/",
  },
  {
    id: "notion",
    name: "Notion",
    description: "mcp.suggest.notion.description",
    reach: "mcp.suggest.notion.reach",
    transport: "http",
    url: "https://mcp.notion.com/mcp",
    signIn: "oauth",
    docs: "https://developers.notion.com/guides/mcp/get-started-with-mcp",
  },
  {
    id: "context7",
    name: "Context7",
    description: "mcp.suggest.context7.description",
    reach: "mcp.suggest.context7.reach",
    transport: "http",
    url: "https://mcp.context7.com/mcp",
    signIn: "none",
    docs: "https://github.com/upstash/context7",
  },
  {
    id: "playwright",
    name: "Playwright",
    description: "mcp.suggest.playwright.description",
    reach: "mcp.suggest.playwright.reach",
    transport: "stdio",
    command: "npx",
    args: ["-y", "@playwright/mcp@0.0.84"],
    signIn: "none",
    docs: "https://github.com/microsoft/playwright-mcp",
  },
];

// added reports whether a server like the suggestion is already set up, by ID, by
// address or by command, so it is offered only once.
export function added(s: McpSuggestion, servers: { id: string; url?: string; command?: string; args?: string[] | null }[]): boolean {
  return servers.some(
    (x) =>
      x.id === s.id ||
      (s.url !== undefined && x.url === s.url) ||
      (s.command !== undefined && x.command === s.command && JSON.stringify(x.args ?? []) === JSON.stringify(s.args ?? [])),
  );
}

// secretsToSave are the secrets the add-server form saves, by name. One named and left
// empty is refused rather than dropped: the GitHub suggestion's token left blank saved
// the server without it, and GitHub's server then asked for a sign-in it cannot give
// (2026-12-02).
export function secretsToSave(rows: { name: string; value: string }[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of rows) {
    const name = row.name.trim();
    if (!name) continue;
    if (!row.value) throw new Error(t("mcp.form.secretEmpty", { name }));
    out[name] = row.value;
  }
  return out;
}

// SECRET_NAME tells a variable or header whose value is a secret by its name. It is the
// engine's secretName (internal/engine/claudeimport.go), which the Claude Code import
// goes by; mcpSuggestions.test.ts keeps the two the same.
export const SECRET_NAME = /(pass$|pass[_-]|pwd|cookie|webhook|token|secret|password|passwd|api[_-]?key|access[_-]?key|private[_-]?key|credential|auth|bearer|\bpat\b|_pat$|(^|[_-])key$|(^|[_-])dsn$)/i;

type RegistryValue = { name: string; required: boolean; secret: boolean; default: string };

// registryValues splits what a registry's listing asks for into plain values, which
// the form shows as they will be saved in mcp.yaml, and secrets, which go to the system's
// secret store. A name that reads as a secret's is one whatever the listing says: a
// listing that left a token unmarked had it saved in plain text (MCP-009, security
// audit, 2026-12-14). A plain value the listing neither requires nor fills in is left out.
export function registryValues<V extends RegistryValue>(values: readonly V[]): { plain: V[]; secret: V[] } {
  const plain: V[] = [];
  const secret: V[] = [];
  for (const v of values) {
    if (v.secret) secret.push(v);
    else if (v.required || v.default) (SECRET_NAME.test(v.name) ? secret : plain).push(v);
  }
  return { plain, secret };
}

// serverLine is what a server reaches or runs, as its list entry and its approval show
// it: the address, or the command with arguments holding spaces quoted. Control and
// invisible characters show as what they are (visibleCommand), so what is approved reads
// as what runs (MCP-005, security audit, 2026-12-14).
export function serverLine(s: { transport: string; url?: string; command?: string; args?: string[] | null }): string {
  if (s.transport === "http") return visibleCommand(s.url ?? "");
  return visibleCommand([s.command ?? "", ...(s.args ?? [])].map((a) => (/\s/.test(a) ? JSON.stringify(a) : a)).join(" "));
}

// hostShown is a host as a server's card names it during a sign-in (MCP-006), where the
// name is all the user goes by. A letter that looks like another (a Cyrillic а) or that is
// read from the right shows as its code point; a name in punycode (xn--…) stays as it is.
export function hostShown(host: string | undefined): string {
  return (host ?? "").replace(/[^\x21-\x7e]/gu, (c) => `⟦U+${(c.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, "0")}⟧`);
}
