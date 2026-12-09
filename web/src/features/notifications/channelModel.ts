import { z } from 'zod';
import type { components } from '../../api/schema';
import type { TFunction } from '../../i18n/types.ts';

export type Channel = components['schemas']['ChannelView'];
export type Body = components['schemas']['ChannelBody'];
export type Kind = 'email' | 'webhook';
export type Security = 'starttls' | 'tls' | 'none';
export type Language = 'en' | 'de';

/** Every event kind a channel can receive, in the order the form lists them. */
export const EVENT_KINDS = ['run_failed', 'run_missed', 'run_recovered', 'agent_offline', 'agent_online', 'restore_finished', 'restore_failed'] as const;
export type EventKind = (typeof EVENT_KINDS)[number];

/** Every field of the form; the ones of the other type stay unused. */
export interface Values {
  name: string;
  type: Kind;
  language: Language;
  /** The checked events. All checked is sent as `events: []`. */
  events: EventKind[];
  host: string;
  port: string;
  security: Security;
  username: string;
  password: string;
  from: string;
  /** One address per line. */
  to: string;
  url: string;
  signing_secret: string;
}

/** The fields of a 422 the form renders an input for. */
export const FIELDS = [
  'name',
  'language',
  'events',
  'email.host',
  'email.port',
  'email.security',
  'email.username',
  'email.password',
  'email.from',
  'email.to',
  'webhook.url',
  'webhook.signing_secret',
];

export const kindOf = (channel?: Channel): Kind => (channel?.type === 'webhook' ? 'webhook' : 'email');

const lines = (text: string) =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);

// Secrets are optional on both types, so an empty one is simply left out.
export function schema(t: TFunction, kind: Kind) {
  const required = t('common.required');
  const base = {
    name: z.string().trim().min(1, required),
    type: z.enum(['email', 'webhook']),
    language: z.enum(['en', 'de']),
    events: z.array(z.enum(EVENT_KINDS)).min(1, t('notifications.form.eventsRequired')),
  };
  if (kind === 'webhook') {
    return z.object({ ...base, url: z.string().trim().min(1, required), signing_secret: z.string() });
  }
  return z
    .object({
      ...base,
      host: z.string().trim().min(1, required),
      port: z
        .string()
        .trim()
        .refine((p) => p === '' || (/^\d+$/.test(p) && Number(p) >= 1 && Number(p) <= 65535), t('notifications.form.portInvalid')),
      security: z.enum(['starttls', 'tls', 'none']),
      username: z.string().trim(),
      password: z.string(),
      from: z.string().trim().min(1, required),
      to: z.string().refine((v) => lines(v).length > 0, required),
    })
    // The hub drops a password that has no username; say so instead.
    .refine((v) => v.password === '' || v.username !== '', { path: ['password'], message: t('notifications.form.passwordNeedsUsername') });
}

// All events checked means "every kind", including kinds added later: `[]`.
// Empty secrets are omitted, so the hub keeps the stored ones.
export function toBody(v: Values): Body {
  const common = { name: v.name, type: v.type, language: v.language, events: v.events.length === EVENT_KINDS.length ? [] : EVENT_KINDS.filter((e) => v.events.includes(e)) };
  if (v.type === 'webhook') {
    return { ...common, webhook: { url: v.url, ...(v.signing_secret ? { signing_secret: v.signing_secret } : {}) } };
  }
  return {
    ...common,
    email: {
      host: v.host,
      ...(v.port === '' ? {} : { port: Number(v.port) }),
      security: v.security,
      ...(v.username ? { username: v.username } : {}),
      ...(v.password ? { password: v.password } : {}),
      from: v.from,
      to: lines(v.to),
    },
  };
}

export function defaults(channel?: Channel): Values {
  const kind = kindOf(channel);
  const events = (channel?.events ?? []).length === 0 ? [...EVENT_KINDS] : EVENT_KINDS.filter((e) => channel?.events?.includes(e));
  return {
    name: channel?.name ?? '',
    type: kind,
    language: channel?.language === 'de' ? 'de' : 'en',
    events,
    host: channel?.email?.host ?? '',
    port: channel?.email?.port ? String(channel.email.port) : '',
    security: (['starttls', 'tls', 'none'] as const).find((s) => s === channel?.email?.security) ?? 'starttls',
    username: channel?.email?.username ?? '',
    password: '',
    from: channel?.email?.from ?? '',
    to: (channel?.email?.to ?? []).join('\n'),
    url: channel?.webhook?.url ?? '',
    signing_secret: '',
  };
}
