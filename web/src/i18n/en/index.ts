import { enAgents } from './agents.ts';
import { enAuth } from './auth.ts';
import { enCommon } from './common.ts';
import { enFormat } from './format.ts';
import { enJobPage } from './jobPage.ts';
import { enJobs } from './jobs.ts';
import { enOverview } from './overview.ts';
import { enPolicies } from './policies.ts';
import { enShell } from './shell.ts';
import { enStatus } from './status.ts';
import { enTargets } from './targets.ts';

/**
 * The English catalogue, the source of every key (types.ts: Catalogue).
 * One file per area (en/<area>.ts exporting `en<Area>`), registered here
 * and under the same key in de/index.ts. A leaf is a string with `{name}`
 * placeholders, or a plural `{ one, other }` picked by `{count}`.
 */
export const en = {
  agents: enAgents,
  auth: enAuth,
  common: enCommon,
  format: enFormat,
  jobPage: enJobPage,
  jobs: enJobs,
  overview: enOverview,
  policies: enPolicies,
  shell: enShell,
  status: enStatus,
  targets: enTargets,
};
