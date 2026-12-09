import { z } from 'zod';
import type { components } from '../../api/schema';
import type { TFunction } from '../../i18n/types.ts';

export type Target = components['schemas']['TargetView'];
export type Body = components['schemas']['TargetBody'];
export type Kind = 's3' | 'sftp';

// The same rule as the hub's config validation.
const HOST_KEY = /^SHA256:[A-Za-z0-9+/]{43}$/;

/** Every field of the form; the ones of the other type stay unused. */
export interface Values {
  name: string;
  type: Kind;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  path_style: boolean;
  insecure: boolean;
  access_key: string;
  secret_key: string;
  host: string;
  port: string;
  user: string;
  path: string;
  host_key: string;
  private_key: string;
}

/** The fields of a 422 the form renders an input for. */
export const FIELDS = [
  'name',
  's3.endpoint',
  's3.region',
  's3.bucket',
  's3.prefix',
  's3.access_key',
  's3.secret_key',
  'sftp.host',
  'sftp.port',
  'sftp.user',
  'sftp.path',
  'sftp.host_key',
  'sftp.private_key',
];

/** kindOf narrows the API's free-text type; anything but sftp is S3. */
export function kindOf(target?: Target): Kind {
  return target?.type === 'sftp' ? 'sftp' : 's3';
}

// The secrets are required on create; on edit an empty field keeps the stored one.
export function schema(t: TFunction, editing: boolean, kind: Kind) {
  const required = t('common.required');
  const name = z.string().trim().min(1, required);
  const type = z.enum(['s3', 'sftp']);
  const secret = editing ? z.string() : z.string().min(1, required);
  if (kind === 'sftp') {
    return z.object({
      name,
      type,
      host: z.string().trim().min(1, required),
      port: z
        .string()
        .trim()
        .refine((p) => p === '' || (/^\d+$/.test(p) && Number(p) >= 1 && Number(p) <= 65535), t('targets.form.portInvalid')),
      user: z.string().trim().min(1, required),
      path: z.string().trim().min(1, required),
      host_key: z.string().trim().min(1, required).regex(HOST_KEY, t('targets.form.hostKeyInvalid')),
      private_key: secret,
    });
  }
  return z.object({
    name,
    type,
    endpoint: z.string().trim(),
    region: z.string().trim(),
    bucket: z.string().trim().min(1, required),
    prefix: z.string().trim(),
    path_style: z.boolean(),
    insecure: z.boolean(),
    access_key: secret,
    secret_key: secret,
  });
}

// Secrets are write-only: an empty one is left out, so the hub keeps it.
export function toBody(v: Values): Body {
  if (v.type === 'sftp') {
    return {
      name: v.name,
      type: 'sftp',
      sftp: {
        host: v.host,
        port: v.port === '' ? 22 : Number(v.port),
        user: v.user,
        path: v.path,
        host_key: v.host_key,
        ...(v.private_key ? { private_key: v.private_key } : {}),
      },
    };
  }
  return {
    name: v.name,
    type: 's3',
    s3: {
      endpoint: v.endpoint,
      region: v.region,
      bucket: v.bucket,
      prefix: v.prefix,
      path_style: v.path_style,
      insecure: v.insecure,
      ...(v.access_key ? { access_key: v.access_key } : {}),
      ...(v.secret_key ? { secret_key: v.secret_key } : {}),
    },
  };
}

export function defaults(target?: Target): Values {
  return {
    name: target?.name ?? '',
    type: kindOf(target),
    endpoint: target?.s3?.endpoint ?? '',
    region: target?.s3?.region ?? '',
    bucket: target?.s3?.bucket ?? '',
    prefix: target?.s3?.prefix ?? '',
    path_style: target?.s3?.path_style ?? false,
    insecure: target?.s3?.insecure ?? false,
    access_key: '',
    secret_key: '',
    host: target?.sftp?.host ?? '',
    port: String(target?.sftp?.port || 22),
    user: target?.sftp?.user ?? '',
    path: target?.sftp?.path ?? '',
    host_key: target?.sftp?.host_key ?? '',
    private_key: '',
  };
}
