import type { Catalogue } from '../types.ts';
import { deAgents } from './agents.ts';
import { deAuth } from './auth.ts';
import { deCommon } from './common.ts';
import { deFormat } from './format.ts';
import { deJobPage } from './jobPage.ts';
import { deJobs } from './jobs.ts';
import { deOverview } from './overview.ts';
import { dePolicies } from './policies.ts';
import { deShell } from './shell.ts';
import { deStatus } from './status.ts';
import { deTargets } from './targets.ts';

/** The German catalogue: the same areas and keys as en/index.ts. */
export const de: Catalogue = {
  agents: deAgents,
  auth: deAuth,
  common: deCommon,
  format: deFormat,
  jobPage: deJobPage,
  jobs: deJobs,
  overview: deOverview,
  policies: dePolicies,
  shell: deShell,
  status: deStatus,
  targets: deTargets,
};
