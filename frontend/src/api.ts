// One import point for the generated bindings.
export { EngineService } from "../bindings/github.com/FinanceNik/Freeloop/cmd/freeloop";
export type { Budget, Colors, Command, Config, Defaults, Hook, Issue, MCPServer, ModelChoice, ModelSet, AFKRun, AFKStep, Price, Profile, Schedule, ScheduleAFK, Style, Subscription, WorkflowStage } from "../bindings/github.com/FinanceNik/Freeloop/internal/config/models";
export type { IssueDetail, NewIssue, BuildInfo, AFKCommand, AFKPlan, ModelSetInfo, ProfileEfforts, ProfileModels, QAItem, AgentSession, BudgetState, SessionOptionsReport, ActivityReport, ActivityRow, RegistryAgent, RegistryOption, RegistryPage, RegistryServer, AttentionItem, HelpersCost, ArchiveResult, BacklogInfo, ChangedFile, Changes, ChecksInfo, CompareRun, ClaudeImport, ConfigPreview, ConfigRestore, DayCost, FileEntry, FileView, ImportItem, EnvironmentInfo, FileDiff, GitStatus, HarnessInfo, Issue as GitHubIssue, IssueBrief, MCPServerInfo, NodeNeed, NodeStatus, OptimizerCheck, OptimizerInfo, OptimizerStatus, PendingCommand, PolicyCheck, PolicyHook, PolicyOverview, PolicyQuery, PolicyScope, PresetInfo, PriceUpdate, ProjectInfo, ProjectSettings, ProviderInfo, PullRequestInfo, PullRequestText, ProjectCheckInfo, ProjectScriptsInfo, ResourceRef, ReviewInfo, ScheduleInfo, UsageReport, UsageRow, TerminalInfo, TerminalOutput, UpdateInfo, VoiceStatus, WorkCommitCost, WorkReport, WorkSpend, LimitValue, SkillTest, SessionHits, SessionHold, SandboxInfo, SandboxLogin, SubscriptionMonth, SubscriptionValue, SessionMCPContext, SessionTools, SkillCandidate, SkillInfo, SkillList, StageResult, StartWaits, WorkflowInfo, WorkflowSkill, WorkflowStatus } from "../bindings/github.com/FinanceNik/Freeloop/internal/engine/models";
export type { Request as PermissionRequest, Rule } from "../bindings/github.com/FinanceNik/Freeloop/internal/permission/models";
export type { ModelCaps, ModelInfo } from "../bindings/github.com/FinanceNik/Freeloop/internal/provider/models";
export type { Project, Session } from "../bindings/github.com/FinanceNik/Freeloop/internal/session/models";
export type { Option as SessionOption } from "../bindings/github.com/FinanceNik/Freeloop/internal/harness/models";
export type { Blocked } from "../bindings/github.com/FinanceNik/Freeloop/internal/netguard/models";

// Must match EventName, ConfigEventName, OpenSessionEventName, OpenHelpEventName,
// FilesDroppedEventName and TerminalEventName in
// cmd/freeloop/main.go.
export const EVENT_NAME = "freeloop:event";
export const CONFIG_EVENT_NAME = "freeloop:config";
export const OPEN_SESSION_EVENT_NAME = "freeloop:open-session";
export const OPEN_HELP_EVENT_NAME = "freeloop:open-help";
export const FILES_DROPPED_EVENT_NAME = "freeloop:files-dropped";
export const TERMINAL_EVENT_NAME = "freeloop:terminal";

// The permission modes are the app's own and are named in the interface's language;
// they live with the slash commands that choose them.
export { MODES, STARTING_MODES, modeHint, modeName } from "./commands.ts";

export function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (typeof err === "object" && err && "message" in err) return String((err as { message: unknown }).message);
  return String(err);
}
