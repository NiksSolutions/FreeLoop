# Skills and MCP servers

Give your agents extra know-how with skills and extra tools with MCP servers.

## What a skill is

A skill is a folder with a `SKILL.md` file that tells an agent how to do one kind of task, plus any scripts and reference files. It uses the open Agent Skills format, so skills written for Claude Code load without changes.

The agent sees only each enabled skill's name and description, and loads the full text when a task matches.

## Install and manage skills

**Settings → Skills** lists every skill FreeLoop found. They live in the skill store, the `skills` folder in FreeLoop's data folder, or in a trusted project's `.freeloop/skills`, `.agents/skills` or `.claude/skills`. FreeLoop never changes project folders, and a project skill hides a store skill with the same name.

![The Skills page with three skills](skills)

Installing copies a skill into the store and leaves the source alone:

- **Install from a folder…** or drop a skill folder or `.zip` on the drop zone.
- Paste a folder path, a `.zip` path or a git URL and click **Preview**. Add `#branch`, `#tag` or `#commit` to pin a git URL. The address of a skill's folder or `SKILL.md` on GitHub or GitLab, copied from the browser, works too; for any other repository, `#branch:folder` names a folder inside it.
- **Import from Claude Code** reads `~/.claude/skills`. Nothing is written back.

Every route shows a preview first, with each skill marked new, up to date, changed or cannot load. Tick the ones you want and click the install button.

Each skill has **On everywhere** and, when a project is chosen, **In this project**. A skill that is off is not listed to the model. A profile can also limit a session to named skills in its **Skills** field.

A git skill offers **Check for updates**, then **Update**, and **Roll back** restores the previous version. **New skill…** starts from a template. **Test…** asks a model once whether it would pick the skill for a prompt you write, which uses tokens.

> A skill's scripts never run by themselves. The built-in agent runs them only through the shell tool, so your mode and rules decide each one like any other command. Claude Code also receives your enabled skills.

## Add an MCP server

MCP servers give an agent extra tools. They run as a command on your computer or are reached over HTTP. Click **Add a server** in **Settings → MCP servers** and fill in the form.

| Field | Meaning |
| --- | --- |
| ID | Names the server. Its tools appear as `mcp__ID__tool`. |
| Transport | Command (stdio) or Remote (Streamable HTTP). |
| Command, Arguments, Variables | For a command server. Arguments go one per line. |
| URL, Headers | For a remote server. |
| Secrets | Kept in {{the macOS Keychain|Windows Credential Manager|the system keyring}}, passed as variables or sent as headers. |
| Offer its tools in every session | Turns the server on for everyone. A profile can add servers that are off. |

The quickest start is **Suggested**, further down the same page: GitHub, Linear, Jira, Sentry, Notion, Context7 and Playwright. **Add…** fills in the form, and you save and approve it like any other server. Each card says where the server runs and what it can reach.

**Browse a registry…** fills in the form from the official MCP registry or an address of your own. **Import from Claude Code…** copies servers from Claude Code's settings.

## Approve and sign in

A new server shows **needs approval** and the exact command or URL it would run. Click **Approve and start**. A later change to what it runs or where it connects, including variables, headers or secret names, asks again.

![Two MCP servers waiting for approval](mcp)

A remote server that wants OAuth shows **needs sign-in**. Click **Sign in…** and finish in your browser. When the sign-in page is on another site than the server, as is common, the server's card names both first, since what you allow there goes to the server. **Open the page** goes on, and **Cancel** ends the sign-in. Tokens stay in {{the macOS Keychain|Windows Credential Manager|the system keyring}}, and **Sign out** removes them.

> Servers run with your privileges. Commands that fetch packages, such as `npx`, carry a warning, so pin a version where you can.

## Use servers in a session

Tools reach the built-in agent as `mcp__server__tool`. Every call asks unless a rule allows it, for example `mcp__github__*`, or the session is in Bypass mode. Plan mode blocks them. To forbid a tool or a whole server, for external agents too, add a deny rule in **Settings → Policy** or in the session's **Approvals** tab: your servers are in its list of tools. If a server crashes, your next message in the session starts it again; one you stopped on the **MCP servers** page stays stopped.

- The plug next to the message box, **Attach an MCP resource**, attaches a server's resource to your next message. It is always there: when the session uses no server, or its servers have not started yet, it says so, and **Add or install an MCP server** opens the **MCP servers** page.
- A server's prompts appear as slash commands marked **MCP prompt**.
- External agents get the approved servers that are on, plus those in the profile's **MCP servers** field, but none that a deny rule closes completely. Remote servers go only to agents that support HTTP. An agent gets them when it starts: for one already running to take up a server or skill you changed, use **Restart the agent when idle** under Tools in the session's **Settings** tab, the gear in the right panel. It stops once its turn is over, and your next message starts it again and loads the session.
