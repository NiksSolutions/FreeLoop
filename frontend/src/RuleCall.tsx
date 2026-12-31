import { useEffect, useId, useState, type FormEvent } from "react";
import { EngineService, type MCPServerInfo, type Rule } from "./api.ts";
import { t } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";
import { afterAdding, ANY_MCP, emptyIsAny, isMCP, mayAdd, newRule, plainStar, RULE_TOOLS, serverTools, toolHints, type RuleForm } from "./rules.ts";

// The user's MCP servers, for a form that names their tools. version changes when the
// config files were read again. Where they cannot be listed the forms still take any
// server's tool by name.
export function useMCPServers(version: unknown): MCPServerInfo[] {
  const [servers, setServers] = useState<MCPServerInfo[]>([]);
  useEffect(() => {
    let current = true;
    EngineService.ListMCPServers()
      .then((list) => {
        if (current) setServers(list ?? []);
      })
      .catch(() => {});
    return () => {
      current = false;
    };
  }, [version]);
  return servers;
}

// A box for an MCP tool's name, which suggests the tools of the servers that have run.
// tool is the start the name already has.
export function MCPToolInput({ servers, tool, label, placeholder, value, onChange }: { servers: MCPServerInfo[]; tool: string; label: string; placeholder: string; value: string; onChange: (value: string) => void }) {
  const names = useId();
  return (
    <>
      <input className="rule-tool-name" aria-label={label} placeholder={placeholder} list={names} value={value} onChange={(e) => onChange(e.target.value)} />
      <datalist id={names}>
        {toolHints(servers, tool).map((name) => (
          <option key={name} value={name} />
        ))}
      </datalist>
    </>
  );
}

// useRuleForm is what both forms do with a rule: hold what is typed, and add it once.
// save adds it; brief is the narrow form in the session's panel.
export function useRuleForm(start: RuleForm, save: (rule: Rule) => Promise<unknown>, onError: (err: unknown) => void, brief = false) {
  const [form, setForm] = useState(start);
  const ready = mayAdd(form, brief);
  const add = (e: FormEvent) => {
    e.preventDefault();
    if (!ready) return;
    setForm({ ...form, sent: true });
    save(newRule(form))
      .then(() => setForm((now) => afterAdding(now, form)))
      .catch((err) => {
        setForm((now) => ({ ...now, sent: false }));
        onError(err);
      });
  };
  return { form, ready, add, change: (part: Partial<RuleForm>) => setForm({ ...form, ...part, sent: false }) };
}

interface Props {
  tool: string;
  pattern: string;
  version: unknown;
  // Short examples, for the narrow form in the session's panel.
  brief?: boolean;
  onChange: (call: { tool: string; pattern: string }) => void;
}

// What a rule is about, as both forms ask it: a tool, the agent's or an MCP server's, and
// which of its calls.
export default function RuleCall({ tool, pattern, version, brief, onChange }: Props) {
  const servers = useMCPServers(version);
  const listed = tool === ANY_MCP || servers.some((s) => serverTools(s.id) === tool);
  const type = (typed: string) => onChange({ tool, pattern: typed });
  return (
    <>
      <select className="rule-tool" value={tool} onChange={(e) => onChange({ tool: e.target.value, pattern })} aria-label={t("rules.tool")}>
        {RULE_TOOLS.map((name) => (
          <option key={name} value={name}>
            {name === "*" ? t("panel.rules.anyTool") : name}
          </option>
        ))}
        <optgroup label={t("rules.mcp")}>
          {servers.map((s) => (
            <option key={s.id} value={serverTools(s.id)}>
              {s.name || s.id}
            </option>
          ))}
          {/* A server removed while the form had it chosen stays what the rule is about. */}
          {isMCP(tool) && !listed && <option value={tool}>{tool}</option>}
          <option value={ANY_MCP}>{t("rules.mcp.any")}</option>
        </optgroup>
      </select>
      {isMCP(tool) ? (
        <MCPToolInput servers={servers} tool={tool} label={t("rules.mcp.tool")} placeholder={t(tool === ANY_MCP ? "rules.mcp.anyPlaceholder" : "rules.mcp.placeholder")} value={pattern} onChange={type} />
      ) : tool === "shell" ? (
        <input aria-label={t("rules.command")} placeholder={brief ? "git *" : t("rules.command.placeholder")} value={pattern} onChange={(e) => type(e.target.value)} />
      ) : (
        <input aria-label={t("panel.rules.path")} placeholder={emptyIsAny(tool, brief) ? t("rules.path.placeholder") : "src/**"} value={pattern} onChange={(e) => type(e.target.value)} />
      )}
    </>
  );
}

// Said under a form about to allow an MCP tool, which only the built-in agent goes by
// (OQ-069).
export function AllowsMCPNote({ effect, tool }: { effect: string; tool: string }) {
  return effect === "allow" && isMCP(tool) ? <p className="muted">{t("rules.mcp.allowNote")}</p> : null;
}

// Said beside a rule, and under the form while it is typed, whose * does not do what it
// looks like (SEC-002): a deny rule written git push* stops no push.
export function StarNote({ rule, className = "" }: { rule: Pick<Rule, "command" | "literal">; className?: string }) {
  const plain = plainStar(rule);
  if (!plain) return null;
  const star = <code>*</code>;
  return (
    <div className={`warn-text ${className}`}>
      {plain.prefix ? tNodes("rules.star.prefix", { star, prefix: <code>{plain.prefix}</code>, rule: <code>{plain.prefix} *</code> }) : tNodes("rules.star", { star })}
    </div>
  );
}
