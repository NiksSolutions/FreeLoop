import type { ReactNode } from "react";

// Small line icons drawn in the text colour. The paths come from Lucide
// (https://lucide.dev, ISC licence: Copyright (c) Lucide Contributors), whose
// licence the release's notices carry from internal/sbom/copied/lucide. An icon
// from anywhere else needs its own entry there.

function Icon({ children, size = 15, viewBox = "0 0 24 24" }: { children: ReactNode; size?: number; viewBox?: string }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox={viewBox}
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {children}
    </svg>
  );
}

export function CopyIcon() {
  return (
    <Icon>
      <rect x="9" y="9" width="13" height="13" rx="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </Icon>
  );
}

export function CheckIcon() {
  return (
    <Icon>
      <path d="M20 6 9 17l-5-5" />
    </Icon>
  );
}

export function RewindIcon() {
  return (
    <Icon>
      <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
      <path d="M3 3v5h5" />
    </Icon>
  );
}

// LayoutIcon draws a workspace layout of n panes (GUI-017): one, two side
// by side, one large and two stacked, or four in a grid.
export function LayoutIcon({ n }: { n: 1 | 2 | 3 | 4 }) {
  return (
    <Icon>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      {n > 1 ? <line x1="12" y1="4" x2="12" y2="20" /> : <></>}
      {n === 3 ? <line x1="12" y1="12" x2="21" y2="12" /> : <></>}
      {n === 4 ? <line x1="3" y1="12" x2="21" y2="12" /> : <></>}
    </Icon>
  );
}

// The mark, from the author's website: three circles whose colours mix where they meet.
export function Logo({ size = 18 }: { size?: number }) {
  return (
    <svg className="logo" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true" focusable="false">
      <circle cx="32" cy="23.38" r="16.5" fill="#6dcade" fillOpacity="0.7" />
      <circle cx="22.04" cy="40.62" r="16.5" fill="#7da0ee" fillOpacity="0.7" />
      <circle cx="41.96" cy="40.62" r="16.5" fill="#f3dc80" fillOpacity="0.7" />
    </svg>
  );
}

export function FilterIcon() {
  return (
    <Icon>
      <path d="M10 20a1 1 0 0 0 .553.895l2 1A1 1 0 0 0 14 21v-7a2 2 0 0 1 .517-1.341L21.74 4.67A1 1 0 0 0 21 3H3a1 1 0 0 0-.742 1.67l7.225 7.989A2 2 0 0 1 10 14z" />
    </Icon>
  );
}

export function ChevronIcon() {
  return (
    <Icon size={12}>
      <path d="m9 18 6-6-6-6" />
    </Icon>
  );
}

export function PaperclipIcon() {
  return (
    <Icon>
      <path d="m16 6-8.414 8.586a2 2 0 0 0 2.829 2.829l8.414-8.586a4 4 0 1 0-5.657-5.657l-8.379 8.551a6 6 0 1 0 8.485 8.485l8.379-8.551" />
    </Icon>
  );
}

// The plug Settings shows for MCP servers, on the composer's button for their resources.
export function PlugIcon() {
  return (
    <Icon>
      <path d="M12 22v-5" />
      <path d="M9 8V2" />
      <path d="M15 8V2" />
      <path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z" />
    </Icon>
  );
}

export function CloseIcon() {
  return (
    <Icon size={14}>
      <path d="M18 6 6 18" />
      <path d="m6 6 12 12" />
    </Icon>
  );
}

export function ForkIcon() {
  return (
    <Icon>
      <line x1="6" y1="3" x2="6" y2="15" />
      <circle cx="18" cy="6" r="3" />
      <circle cx="6" cy="18" r="3" />
      <path d="M18 9a9 9 0 0 1-9 9" />
    </Icon>
  );
}

// Voice input (GUI-050): Lucide's mic.
export function MicIcon() {
  return (
    <Icon>
      <path d="M12 19v3" />
      <path d="M19 10v2a7 7 0 0 1-14 0v-2" />
      <rect x="9" y="2" width="6" height="13" rx="3" />
    </Icon>
  );
}

export function StopIcon() {
  return (
    <Icon size={13}>
      <rect x="6" y="6" width="12" height="12" rx="2" />
    </Icon>
  );
}

// The pages of Settings and the layout switch, drawn on a 16 grid (GUI-041). One module
// holds every icon, so they share a style.
const PATHS: Record<string, string> = {
  back: "M10 3.5 5.5 8l4.5 4.5",
  "panes-1": "M2.5 3.5h11v9h-11z",
  "panes-2": "M2.5 3.5h11v9h-11zM8 3.5v9",
  "panes-3": "M2.5 3.5h11v9h-11zM8 3.5v9M8 8h5.5",
  "panes-4": "M2.5 3.5h11v9h-11zM8 3.5v9M2.5 8h11",
  providers: "M8 2.5 13 5.25v5.5L8 13.5 3 10.75v-5.5L8 2.5ZM3 5.25 8 8l5-2.75M8 8v5.5",
  profiles: "M3 4h10M3 8h10M3 12h6",
  skills: "M8 2.5l1.6 3.6 3.9.4-2.9 2.6.8 3.9L8 11l-3.4 2 .8-3.9-2.9-2.6 3.9-.4L8 2.5Z",
  mcp: "M6 2.5v3M10 2.5v3M4.5 5.5h7v2.5a3.5 3.5 0 0 1-7 0V5.5ZM8 11.5v2",
  optimizers: "M2.5 4h11l-4.2 4.6v4.1l-2.6-1.3V8.6L2.5 4Z",
  workflows: "M3 3.5h4v3H3zM9 9.5h4v3H9zM5 6.5v3.5h4",
  rules: "M8 2.5 13 4.5v3.5c0 3-2.2 5-5 6-2.8-1-5-3-5-6V4.5l5-2Z",
  environments: "M2.5 4.5a1.5 1.5 0 0 1 1.5-1.5h8a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5v-7ZM5 6.5 7 8l-2 1.5M8.5 10H11",
  appearance: "M8 2.5a5.5 5.5 0 1 0 0 11V2.5ZM8 2.5a5.5 5.5 0 0 1 0 11",
  keyboard: "M2.5 4.5h11v7h-11zM5 7h.01M8 7h.01M11 7h.01M5.5 9.5h5",
  sessions: "M3 3.5h10v7H7l-3 2.5v-2.5H3z",
  costs: "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11ZM9.8 6.2c-.3-.6-1-1-1.8-1-1 0-1.8.6-1.8 1.4 0 1.8 3.6.9 3.6 2.8 0 .8-.8 1.4-1.8 1.4-.8 0-1.5-.4-1.8-1M8 4.2v7.6",
  permissions: "M4 7.5h8v6H4zM5.5 7.5V5.5a2.5 2.5 0 0 1 5 0v2",
  network: "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11ZM2.5 8h11M8 2.5c1.5 1.5 2.2 3.4 2.2 5.5S9.5 12 8 13.5C6.5 12 5.8 10.1 5.8 8S6.5 4 8 2.5Z",
  data: "M3.5 4c0-.8 2-1.5 4.5-1.5s4.5.7 4.5 1.5-2 1.5-4.5 1.5S3.5 4.8 3.5 4ZM3.5 4v8c0 .8 2 1.5 4.5 1.5s4.5-.7 4.5-1.5V4M3.5 8c0 .8 2 1.5 4.5 1.5s4.5-.7 4.5-1.5",
  schedules: "M8 2.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11ZM8 5v3l2 1.5",
  voice: "M6 2.5h4v6.5a2 2 0 0 1-4 0V2.5ZM3.5 7.5v1a4.5 4.5 0 0 0 9 0v-1M8 13v1.5",
  phone: "M5 2.5h6a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1v-9a1 1 0 0 1 1-1ZM7 11.5h2",
  general:
    "M6.9 2.5h2.2l.3 1.6 1.2.7 1.5-.6 1.1 1.9-1.2 1v1.4l1.2 1-1.1 1.9-1.5-.6-1.2.7-.3 1.6H6.9l-.3-1.6-1.2-.7-1.5.6-1.1-1.9 1.2-1V7.1l-1.2-1 1.1-1.9 1.5.6 1.2-.7.3-1.6ZM8 6.2a1.8 1.8 0 1 0 0 3.6 1.8 1.8 0 0 0 0-3.6Z",
};

export function NavIcon({ name }: { name: string }) {
  return (
    <svg className="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" focusable="false">
      <path d={PATHS[name]} fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function line(...d: string[]) {
  return d.map((p, i) => <path key={i} d={p} />);
}

// Actions shown as an icon alone (GUI-041). Each button using one names its action in
// aria-label and title; the icon is never the name.
export const PanelRightIcon = () => <Icon><rect x="3" y="3" width="18" height="18" rx="2" /><path d="M15 3v18" /></Icon>;
export const CompactIcon = () => <Icon>{line("M4 14h6v6", "M20 10h-6V4", "M14 10l7-7", "M3 21l7-7")}</Icon>;
export const ExpandIcon = () => <Icon>{line("M15 3h6v6", "M9 21H3v-6", "M21 3l-7 7", "M3 21l7-7")}</Icon>;
export const MoreIcon = () => (
  <Icon>
    <circle cx="12" cy="12" r="1" />
    <circle cx="19" cy="12" r="1" />
    <circle cx="5" cy="12" r="1" />
  </Icon>
);
export const NewSessionIcon = () => (
  <Icon>
    {line(
      "M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7",
      "M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z",
    )}
  </Icon>
);
export const BellIcon = () => (
  <Icon>
    {line("M10.268 21a2 2 0 0 0 3.464 0", "M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326")}
  </Icon>
);
export const BoardIcon = () => <Icon><rect x="3" y="3" width="18" height="18" rx="2" />{line("M9 3v18", "M15 3v18")}</Icon>;
export const BookIcon = () => <Icon>{line("M12 7v14", "M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z")}</Icon>;
export const UsageIcon = () => <Icon>{line("M3 3v16a2 2 0 0 0 2 2h16", "M18 17V9", "M13 17V5", "M8 17v-3")}</Icon>;
export const SendIcon = () => <Icon>{line("m5 12 7-7 7 7", "M12 19V5")}</Icon>;
export const QueueIcon = () => <Icon>{line("M11 12H3", "M16 6H3", "M16 18H3", "M18 9v6", "M21 12h-6")}</Icon>;
export const UpIcon = () => <Icon>{line("m18 15-6-6-6 6")}</Icon>;
export const DownIcon = () => <Icon>{line("m6 9 6 6 6-6")}</Icon>;
export const AllowedIcon = () => <Icon>{line("M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z", "m9 12 2 2 4-4")}</Icon>;
export const RuleIcon = () => <Icon>{line("M15 12h-5", "M15 8h-5", "M19 17V5a2 2 0 0 0-2-2H4", "M8 21h12a2 2 0 0 0 2-2v-1a1 1 0 0 0-1-1H11a1 1 0 0 0-1 1v1a2 2 0 1 1-4 0V5a2 2 0 1 0-4 0v2a1 1 0 0 0 1 1h3")}</Icon>;
export const PenIcon = () => <Icon>{line("M21.17 6.81a1 1 0 0 0-3.98-3.99L3.84 16.17a2 2 0 0 0-.5.83l-1.32 4.35a.5.5 0 0 0 .62.62l4.35-1.32a2 2 0 0 0 .83-.5z", "m15 5 4 4")}</Icon>;
// A tool call's kind (GUI-042): a command, a read, a search, the web. The prompt sign
// fills only part of Lucide's box, so it is drawn from a smaller one to weigh as the others do.
export const TerminalIcon = () => <Icon viewBox="3 3 18 18">{line("M12 19h8", "m4 17 6-6-6-6")}</Icon>;
export const FileIcon = () => <Icon>{line("M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z", "M14 2v4a2 2 0 0 0 2 2h4", "M10 9H8", "M16 13H8", "M16 17H8")}</Icon>;
export const SearchIcon = () => (
  <Icon>
    <circle cx="11" cy="11" r="8" />
    {line("m21 21-4.34-4.34")}
  </Icon>
);
export const GlobeIcon = () => (
  <Icon>
    <circle cx="12" cy="12" r="10" />
    {line("M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20", "M2 12h20")}
  </Icon>
);
export const InfoIcon = () => (
  <Icon>
    <circle cx="12" cy="12" r="10" />
    {line("M12 16v-4", "M12 8h.01")}
  </Icon>
);

// The session panel's tabs (GUI-001), which show their icon alone where their names do
// not fit, and what its lists and the file viewer do: Lucide's list-checks, diff, folder,
// plus and chevron-left.
export const PlanIcon = () => <Icon>{line("m3 17 2 2 4-4", "m3 7 2 2 4-4", "M13 6h8", "M13 12h8", "M13 18h8")}</Icon>;
export const DiffIcon = () => <Icon>{line("M12 3v14", "M5 10h14", "M5 21h14")}</Icon>;
export const FolderIcon = () => (
  <Icon>{line("M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z")}</Icon>
);
export const PlusIcon = () => <Icon size={13}>{line("M5 12h14", "M12 5v14")}</Icon>;
export const BackIcon = () => <Icon size={14}>{line("m15 18-6-6 6-6")}</Icon>;

// A git branch, from Lucide's git-branch: marks a session in a repository.
// What holds a session (GUI-058): in the box, not in the one it was given, or on another machine.
export const BoxIcon = () => <Icon>{line("M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z", "m3.3 7 8.7 5 8.7-5", "M12 22V12")}</Icon>;
export const AlertIcon = () => <Icon>{line("m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3", "M12 9v4", "M12 17h.01")}</Icon>;
export const ServerIcon = () => <Icon><rect x="2" y="2" width="20" height="8" rx="2" /><rect x="2" y="14" width="20" height="8" rx="2" />{line("M6 6h.01", "M6 18h.01")}</Icon>;

export const GitBranchIcon = () => (
  <Icon size={12}>
    {line("M6 3v12", "M18 9a9 9 0 0 1-9 9")}
    <circle cx="18" cy="6" r="3" />
    <circle cx="6" cy="18" r="3" />
  </Icon>
);

