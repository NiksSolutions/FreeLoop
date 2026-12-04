// What a session's message box offers beyond the text (MCP-007, WFL-002, WFL-008): the
// resources and prompts of its MCP servers, its workflow and the project's AFK run, and
// the slash commands they, the modes and the agent make. Taken out of SessionView.tsx,
// whose pickers and stage strip use them.
import { useEffect, useEffectEvent, useMemo, useState } from "react";
import { EngineService, type AFKRun, type Session, type SessionMCPContext, type WorkflowInfo } from "./api.ts";
import type { viewOf } from "./transcript.ts";
import { modeCommands, type SlashCommand } from "./commands.ts";
import { stageCommands, withoutStageSkills } from "./workflows.ts";
import { t } from "./i18n.ts";

type View = ReturnType<typeof viewOf>;

export function useSessionCommands({
  session,
  view,
  modeAllowed,
  loc,
  onError,
}: {
  session: Session;
  view: View;
  modeAllowed: (mode: string) => boolean;
  // The language in force, which the commands' words are written in (GUI-048).
  loc: string;
  onError: (err: unknown) => void;
}) {
  // The resources and prompts of the session's MCP servers (MCP-007), read
  // when the session opens and again when a picker opens, since servers
  // start in the background.
  const [mcp, setMcp] = useState<SessionMCPContext | null>(null);
  const refreshMcp = () =>
    EngineService.SessionMCP(session.id)
      .then(setMcp)
      .catch(() => setMcp(null));
  const refreshMcpNow = useEffectEvent(refreshMcp);
  useEffect(() => {
    refreshMcpNow();
  }, [session.id, view.running]);
  // Workflows (WFL-002): the session's workflow's stages are slash commands.
  const [workflows, setWorkflows] = useState<WorkflowInfo[]>([]);
  const loadWorkflows = () =>
    EngineService.Workflows()
      .then((list) => setWorkflows(list ?? []))
      .catch(onError);
  const loadWorkflowsNow = useEffectEvent(loadWorkflows);
  useEffect(() => {
    loadWorkflowsNow();
  }, [session.id]);
  const workflow = workflows.find((w) => w.id === session.workflow);
  const setWorkflow = (id: string) => EngineService.SetWorkflow(session.id, id).catch(onError);
  // The project's AFK run, for the stage strip's AFK stage (WFL-008).
  const [afkRun, setAfkRun] = useState<AFKRun | null>(null);
  const workflowId = workflow?.id;
  useEffect(() => {
    if (!workflowId) return setAfkRun(null);
    const load = () =>
      EngineService.Backlog(session.projectRoot, workflowId)
        .then((b) => setAfkRun(b.run ?? null))
        .catch(() => setAfkRun(null));
    load();
    const timer = setInterval(load, 10000);
    return () => clearInterval(timer);
  }, [workflowId, session.projectRoot, view.running]);
  const commands = useMemo<SlashCommand[]>(
    () => [
      ...modeCommands().filter((c) => modeAllowed(c.mode ?? "")),
      ...stageCommands(workflow),
      // The agent's own command for a stage's skill would duplicate the stage (WFL-008).
      ...withoutStageSkills(view.commands, workflow).map((c) => ({ name: c.name, description: c.description, hint: c.input?.hint || undefined })),
      ...(mcp?.prompts ?? []).map((p) => ({
        name: p.command,
        description: p.description || p.title || t("session.promptFrom", { server: p.server }),
        prompt: { server: p.server, name: p.name, arguments: p.arguments ?? [] },
      })),
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the language is a cache key: the words come from t(), which reads it
    [view.commands, modeAllowed, mcp, workflow, loc],
  );
  return { mcp, refreshMcp, workflows, loadWorkflows, workflow, setWorkflow, afkRun, commands };
}
