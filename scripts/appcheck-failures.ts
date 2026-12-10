// Counts which app checks failed on CI across its recent runs (NFR-REL-003), from the
// annotations scripts/appcheck/annotate.sh leaves on a failed appcheck job, which GitHub's
// API gives without a sign-in. A run's earlier attempts count too, since a job run again
// and passed hides the first failure. A check that fails in more than one run is the one
// to look at; one that fails once may be the runner's.
//
//   node scripts/appcheck-failures.ts [runs]
//
// runs is how many of the latest runs with an app check to read, 30 by default: the
// dry runs and the tags', as a push runs none. APPCHECK_REPO names another repository
// (owner/name). Without a sign-in GitHub answers 60 requests an hour: one for the list,
// one for each run and one for each failed app check.

const repo = process.env.APPCHECK_REPO || "NiksSolutions/FreeLoop";
const wanted = Number(process.argv[2] ?? 30);

interface Run { id: number; event: string; head_branch: string; head_sha: string; created_at: string; html_url: string }
interface Job { id: number; name: string; conclusion: string | null; run_attempt: number }
interface Note { annotation_level: string; title: string | null; message: string }

const api = async <T>(path: string): Promise<T> => {
  const res = await fetch(`https://api.github.com/repos/${repo}/${path}`, { headers: { accept: "application/vnd.github+json" } });
  if (!res.ok) {
    const why = ((await res.json().catch(() => ({}))) as { message?: string }).message ?? "";
    throw new Error(`GitHub answered ${res.status} for ${path}${why ? `: ${why}` : ""}`);
  }
  return (await res.json()) as T;
};

// A failed check's name, without what it saw: drive.swift prints "FAIL  name: detail".
const checkName = (message: string) => message.replace(/^FAIL\s+/, "").split(": ")[0];

const { workflow_runs } = await api<{ workflow_runs: Run[] }>("actions/workflows/ci.yml/runs?status=completed&per_page=100");
const runs = workflow_runs.filter((r) => r.event === "workflow_dispatch" || /^v\d/.test(r.head_branch)).slice(0, wanted);
const tally = new Map<string, Set<number>>();
let failedRuns = 0;
for (const run of runs) {
  const { jobs } = await api<{ jobs: Job[] }>(`actions/runs/${run.id}/jobs?filter=all&per_page=100`);
  const failed = jobs.filter((j) => j.name === "appcheck" && j.conclusion === "failure");
  if (failed.length === 0) continue;
  failedRuns++;
  for (const job of failed) {
    const notes = (await api<Note[]>(`check-runs/${job.id}/annotations`)).filter((n) => n.annotation_level === "failure" && n.title?.startsWith("App check"));
    console.log(`${run.created_at.slice(0, 10)}  ${run.head_branch} ${run.head_sha.slice(0, 7)}, attempt ${job.run_attempt}  ${run.html_url}`);
    if (notes.length === 0) console.log("  no annotation of its own: a run before annotate.sh, or one that stopped in its setup");
    for (const n of notes) {
      console.log(`  ${n.title}: ${n.message}`);
      const name = `${n.title}: ${checkName(n.message)}`;
      tally.set(name, (tally.get(name) ?? new Set()).add(run.id));
    }
  }
}
console.log(`\n${failedRuns} of ${runs.length} runs with an app check had it fail at least once.`);
for (const [name, ids] of [...tally].sort((a, b) => b[1].size - a[1].size)) console.log(`${String(ids.size).padStart(3)}  ${name}`);
