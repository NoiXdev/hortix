import { useMemo, useState } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle } from 'lucide-react';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { useOneTimeRequest } from '../../lib/oneTimeRequest.ts';
import { statusQuery } from '../../lib/status.ts';
import { Age } from '../../ui/age.tsx';
import { Button } from '../../ui/button.tsx';
import { CopyBlock } from '../../ui/copy.tsx';
import { Dialog } from '../../ui/dialog.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { Field, Input } from '../../ui/field.tsx';
import { composeSnippet, MAX_TOKEN_USES, validTtl } from './enrollment.ts';

type TokenRequest = components['schemas']['TokenRequest'];
type Token = components['schemas']['CreateTokenOutputBody'];

function schema(t: TFunction) {
  return z.object({
    // The name only fills the snippet, where it must stay a plain YAML value.
    name: z
      .string()
      .trim()
      .min(1, t('common.required'))
      .regex(/^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$/, t('agents.enroll.nameInvalid')),
    max_uses: z
      .string()
      .trim()
      .refine((v) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= MAX_TOKEN_USES, t('agents.enroll.maxUsesInvalid')),
    ttl: z.string().trim().refine(validTtl, t('agents.enroll.ttlInvalid')),
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

// The fields of a 422 the form renders an input for.
const FIELDS = ['max_uses', 'ttl'];

/**
 * EnrollDialog creates an enrollment token (POST /agents/tokens) and shows
 * it once, with the compose snippet that starts the agent on the new host.
 * The token lives only in this dialog's state (useOneTimeRequest), never in
 * a cache, storage or the URL; closing the dialog unmounts it, and
 * reopening starts with the form again. Mount it conditionally.
 */
export function EnrollDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const [name, setName] = useState('');
  const enroll = useOneTimeRequest((body: TokenRequest) => unwrap(api.POST('/api/v1/agents/tokens', { body })));

  return (
    <Dialog open onClose={onClose} title={t('agents.enroll.title')} size="wide" dismissible={!enroll.busy}>
      {enroll.data ? (
        <EnrollResult token={enroll.data} name={name} onClose={onClose} />
      ) : (
        <EnrollForm
          busy={enroll.busy}
          error={enroll.error}
          onCancel={onClose}
          onSubmit={(v) => {
            setName(v.name);
            enroll.run({ max_uses: Number(v.max_uses), ttl: v.ttl });
          }}
        />
      )}
    </Dialog>
  );
}

function EnrollForm({ busy, error, onSubmit, onCancel }: { busy: boolean; error: unknown; onSubmit: (v: Values) => void; onCancel: () => void }) {
  const t = useT();
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm<Values>({ resolver, defaultValues: { name: '', max_uses: '1', ttl: '24h' } });
  const issues = fieldIssues(error, FIELDS);

  return (
    <form onSubmit={handleSubmit(onSubmit)} noValidate className="flex flex-col gap-4">
      <p className="text-sm text-muted">{t('agents.enroll.intro')}</p>
      {issues.unplaced && <ErrorBanner error={error} />}
      <Field id="enroll-name" label={t('agents.enroll.name')} hint={t('agents.enroll.nameHint')} error={errors.name?.message}>
        <Input id="enroll-name" mono autoFocus autoComplete="off" {...register('name')} />
      </Field>
      <div className="grid grid-cols-2 gap-4">
        <Field
          id="enroll-max-uses"
          label={t('agents.enroll.maxUses')}
          hint={t('agents.enroll.maxUsesHint')}
          error={errors.max_uses?.message ?? issues.fields.max_uses}
        >
          <Input id="enroll-max-uses" mono inputMode="numeric" {...register('max_uses')} />
        </Field>
        <Field id="enroll-ttl" label={t('agents.enroll.ttl')} hint={t('agents.enroll.ttlHint')} error={errors.ttl?.message ?? issues.fields.ttl}>
          <Input id="enroll-ttl" mono {...register('ttl')} />
        </Field>
      </div>
      <div className="flex justify-end gap-2">
        <Button onClick={onCancel} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" variant="primary" busy={busy}>
          {t('agents.enroll.create')}
        </Button>
      </div>
    </form>
  );
}

function EnrollResult({ token, name, onClose }: { token: Token; name: string; onClose: () => void }) {
  const t = useT();
  // The image tag is the hub's own version; the agent must match it.
  const version = useQuery(statusQuery).data?.version || 'latest';
  const snippet = composeSnippet({ version, hubUrl: token.hub_url, token: token.token, name });

  return (
    <div className="flex flex-col gap-4">
      <p className="flex gap-2 rounded-md border border-warn/40 bg-warn/10 px-4 py-3 text-sm">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" aria-hidden="true" />
        {t('agents.enroll.once')}
      </p>
      <CopyBlock label={t('agents.enroll.token')} value={token.token} wrap />
      <p className="text-sm text-muted">
        {t('agents.enroll.expires')} <Age date={token.expires_at} />
      </p>
      {!token.hub_url && (
        <p className="rounded-md border border-border bg-ink px-4 py-3 text-sm">{t('agents.enroll.hubUrlMissing')}</p>
      )}
      <CopyBlock label={t('agents.enroll.snippet')} value={snippet} />
      <div className="flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {t('agents.enroll.done')}
        </Button>
      </div>
    </div>
  );
}
