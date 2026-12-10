import type { Catalogue } from '../types.ts';
import { deAccount } from './account.ts';
import { deAgents } from './agents.ts';
import { deAudit } from './audit.ts';
import { deAuth } from './auth.ts';
import { deCommon } from './common.ts';
import { deCredentials } from './credentials.ts';
import { deEncryption } from './encryption.ts';
import { deFormat } from './format.ts';
import { deJobPage } from './jobPage.ts';
import { deJobs } from './jobs.ts';
import { deNotifications } from './notifications.ts';
import { deOverview } from './overview.ts';
import { dePolicies } from './policies.ts';
import { deRestores } from './restores.ts';
import { deShell } from './shell.ts';
import { deStatus } from './status.ts';
import { deSystem } from './system.ts';
import { deTargets } from './targets.ts';
import { deUsers } from './users.ts';

/** The German catalogue: the same areas and keys as en/index.ts. */
export const de: Catalogue = {
  account: deAccount,
  agents: deAgents,
  audit: deAudit,
  auth: deAuth,
  common: deCommon,
  credentials: deCredentials,
  encryption: deEncryption,
  format: deFormat,
  jobPage: deJobPage,
  jobs: deJobs,
  notifications: deNotifications,
  overview: deOverview,
  policies: dePolicies,
  restores: deRestores,
  shell: deShell,
  status: deStatus,
  system: deSystem,
  targets: deTargets,
  users: deUsers,
};
