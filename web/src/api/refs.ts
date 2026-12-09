/**
 * The refs of an in-use 409 (problem `refs`) are plain strings whose meaning
 * depends on what was being deleted (internal/catalog/usedby.go):
 *
 * - a target: the names of the policies that list it;
 * - a policy: "default" when it is the default, and "<agent name>/<job>"
 *   for each job assigned to it;
 * - a credential: "<agent name>/<job>" for each job that uses it;
 * - a notification channel: the names of the policies that route to it.
 *
 * THE RULE for every page: an in-use 409 is shown inline with
 * `<ErrorBanner error={err} refs={{ kind, agents }} />` next to the item
 * (the dialog that asked to delete it), where the refs become links to the
 * pages they name. A toast (`toast.error`) only lists them as text.
 */
export type RefKind = 'target' | 'policy' | 'credential' | 'channel';

/** A ref as shown: `href` when it names something with a page. */
export interface RefLink {
  label: string;
  href?: string;
}

/** An agent as GET /agents lists it; enough to resolve a job ref. */
export interface RefAgent {
  id: string;
  name: string;
}

/**
 * jobPath is the job page of Task 8's route `/jobs/$agent/$job`, keyed by
 * the agent id. Change it here if that route changes.
 */
export function jobPath(agentId: string, job: string): string {
  return `/jobs/${encodeURIComponent(agentId)}/${encodeURIComponent(job)}`;
}

/**
 * refLinks turns the refs of an in-use 409 into labels with links where the
 * referenced item has a page. A job ref links only when `agents` names its
 * host exactly once (refs carry the agent name, job pages its id); the
 * "default" ref and anything unknown stay text.
 */
export function refLinks(kind: RefKind | undefined, refs: string[], agents: RefAgent[] = []): RefLink[] {
  return refs.map((label) => {
    if (kind === 'target' || kind === 'channel') return { label, href: '/policies' };
    if (kind !== 'policy' && kind !== 'credential') return { label };
    const slash = label.indexOf('/');
    if (slash <= 0) return { label };
    const name = label.slice(0, slash);
    const matches = agents.filter((a) => a.name === name);
    return matches.length === 1 ? { label, href: jobPath(matches[0].id, label.slice(slash + 1)) } : { label };
  });
}
