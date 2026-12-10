import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';

/** RestoreLink points at the restore wizard of a job's host for one archive
 *  (/jobs/$agent/$job/restore?archive[&target][&kind=pre-restore]). Without
 *  `target` the wizard picks the archive by key from the job's listing.
 *  Render it for admins only. */
export function RestoreLink({
  agent,
  job,
  archive,
  target,
  preRestore = false,
  children,
}: {
  agent: string;
  job: string;
  archive: string;
  target?: string;
  preRestore?: boolean;
  children: ReactNode;
}) {
  return (
    <Link
      to="/jobs/$agent/$job/restore"
      params={{ agent, job }}
      search={{ archive, ...(target ? { target } : {}), ...(preRestore ? { kind: 'pre-restore' as const } : {}) }}
      className="text-primary hover:underline"
    >
      {children}
    </Link>
  );
}
