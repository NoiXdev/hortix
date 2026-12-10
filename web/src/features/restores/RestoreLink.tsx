import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';

/** RestoreLink points at the restore wizard of a job's host for one archive
 *  (/jobs/$agent/$job/restore?archive&target[&kind=pre-restore]). Render it
 *  for admins only. */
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
  target: string;
  preRestore?: boolean;
  children: ReactNode;
}) {
  return (
    <Link
      to="/jobs/$agent/$job/restore"
      params={{ agent, job }}
      search={preRestore ? { archive, target, kind: 'pre-restore' } : { archive, target }}
      className="text-accent hover:underline"
    >
      {children}
    </Link>
  );
}
