import type { Catalogue } from '../types.ts';
import { deAuth } from './auth.ts';
import { deCommon } from './common.ts';
import { deFormat } from './format.ts';
import { deShell } from './shell.ts';
import { deStatus } from './status.ts';

/** The German catalogue: the same areas and keys as en/index.ts. */
export const de: Catalogue = {
  auth: deAuth,
  common: deCommon,
  format: deFormat,
  shell: deShell,
  status: deStatus,
};
