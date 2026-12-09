import { enAuth } from './auth.ts';
import { enCommon } from './common.ts';
import { enFormat } from './format.ts';
import { enShell } from './shell.ts';
import { enStatus } from './status.ts';

/**
 * The English catalogue, the source of every key (types.ts: Catalogue).
 * One file per area (en/<area>.ts exporting `en<Area>`), registered here
 * and under the same key in de/index.ts. A leaf is a string with `{name}`
 * placeholders, or a plural `{ one, other }` picked by `{count}`.
 */
export const en = {
  auth: enAuth,
  common: enCommon,
  format: enFormat,
  shell: enShell,
  status: enStatus,
};
