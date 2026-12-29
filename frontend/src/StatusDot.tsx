import { statusDot } from "./filters.ts";

// StatusDot is a session's status as a small dot before its title, named for the
// tooltip and screen readers; an idle session has none.
export default function StatusDot({ status }: { status: string }) {
  const { className, label } = statusDot(status);
  if (!className) return <span className="sr-only">{label}</span>;
  return <span className={className} role="img" aria-label={label} title={label} />;
}
