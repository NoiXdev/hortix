import { enAccount } from './account.ts';
import { enAgents } from './agents.ts';
import { enAudit } from './audit.ts';
import { enAuth } from './auth.ts';
import { enCommon } from './common.ts';
import { enCredentials } from './credentials.ts';
import { enEncryption } from './encryption.ts';
import { enFormat } from './format.ts';
import { enJobPage } from './jobPage.ts';
import { enJobs } from './jobs.ts';
import { enNotifications } from './notifications.ts';
import { enOverview } from './overview.ts';
import { enPolicies } from './policies.ts';
import { enRestores } from './restores.ts';
import { enShell } from './shell.ts';
import { enStatus } from './status.ts';
import { enSystem } from './system.ts';
import { enTargets } from './targets.ts';
import { enUsers } from './users.ts';

/**
 * The English catalogue, the source of every key (types.ts: Catalogue).
 * One file per area (en/<area>.ts exporting `en<Area>`), registered here
 * and under the same key in de/index.ts. A leaf is a string with `{name}`
 * placeholders, or a plural `{ one, other }` picked by `{count}`.
 */
export const en = {
  account: enAccount,
  agents: enAgents,
  audit: enAudit,
  auth: enAuth,
  common: enCommon,
  credentials: enCredentials,
  encryption: enEncryption,
  format: enFormat,
  jobPage: enJobPage,
  jobs: enJobs,
  notifications: enNotifications,
  overview: enOverview,
  policies: enPolicies,
  restores: enRestores,
  shell: enShell,
  status: enStatus,
  system: enSystem,
  targets: enTargets,
  users: enUsers,
};
