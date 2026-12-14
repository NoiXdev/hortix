import { useMemo, useState } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle } from 'lucide-react';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import type { components } from '../../api/schema';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { useHoldPage } from '../../lib/holdPage.ts';
import { useOneTimeRequest } from '../../lib/oneTimeRequest.ts';
import { statusQuery } from '../../lib/status.ts';
import { Button, Dialog, FormField, Input, RelativeTime } from '@noix-dev/brix-react';
import { LabelledCopy } from '../../ui/labelled-copy.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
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
 * a cache, storage or the URL. From the request on, only "Done" closes the
 * dialog (Escape, a press outside and route changes are refused, and there
 * is no close cross), which
 * unmounts it with the token; reopening starts with the form again. Mount
 * it conditionally.
 */
export function EnrollDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const [name, setName] = useState('');
  // The image tag of the snippet is the hub's own version: the agent must
  // match it. No token is created before it is known.
  const status = useQuery(statusQuery);
  const version = status.data?.version;
  const enroll = useOneTimeRequest((body: TokenRequest) => unwrap(api.POST('/api/v1/agents/tokens', { body })));
  // From the request until "Done", nothing but that button closes the
  // dialog or leaves the page: the token would be gone.
  useHoldPage(enroll.holding);

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t('agents.enroll.title')}
      persistent={enroll.holding}
      hideClose={enroll.holding}
    >
      {enroll.data && version !== undefined ? (
        <EnrollResult token={enroll.data} name={name} version={version} onClose={onClose} />
      ) : (
        <EnrollForm
          busy={enroll.busy}
          waiting={version === undefined}
          statusError={version === undefined ? status.error : null}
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

interface EnrollFormProps {
  busy: boolean;
  /** The hub version is not known yet: no token can be created. */
  waiting: boolean;
  /** Why the hub version could not be read. */
  statusError: unknown;
  error: unknown;
  onSubmit: (v: Values) => void;
  onCancel: () => void;
}

function EnrollForm({ busy, waiting, statusError, error, onSubmit, onCancel }: EnrollFormProps) {
  const t = useT();
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const form = useForm<Values>({ resolver, defaultValues: { name: '', max_uses: '1', ttl: '24h' } });
  const {
    handleSubmit,
    formState: { errors },
  } = form;
  const issues = fieldIssues(error, FIELDS);

  return (
    <form onSubmit={handleSubmit(onSubmit)} noValidate className="flex flex-col gap-4">
      <p className="text-sm text-muted-foreground">{t('agents.enroll.intro')}</p>
      <ErrorBanner error={statusError} />
      {issues.unplaced && <ErrorBanner error={error} />}
      <FormField id="enroll-name" label={t('agents.enroll.name')} hint={t('agents.enroll.nameHint')} error={errors.name?.message}>
        {(field) => <Input {...field.attrs} className="font-mono" autoFocus autoComplete="off" {...bindText(form, 'name')} />}
      </FormField>
      <div className="grid grid-cols-2 gap-4">
        <FormField
          id="enroll-max-uses"
          label={t('agents.enroll.maxUses')}
          hint={t('agents.enroll.maxUsesHint')}
          error={errors.max_uses?.message ?? issues.fields.max_uses}
        >
          {(field) => <Input {...field.attrs} className="font-mono" inputMode="numeric" {...bindText(form, 'max_uses')} />}
        </FormField>
        <FormField id="enroll-ttl" label={t('agents.enroll.ttl')} hint={t('agents.enroll.ttlHint')} error={errors.ttl?.message ?? issues.fields.ttl}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'ttl')} />}
        </FormField>
      </div>
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onCancel} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" variant="default" loading={busy || (waiting && !statusError)} disabled={waiting}>
          {t('agents.enroll.create')}
        </Button>
      </div>
    </form>
  );
}

function EnrollResult({ token, name, version, onClose }: { token: Token; name: string; version: string; onClose: () => void }) {
  const t = useT();
  const snippet = composeSnippet({ version, hubUrl: token.hub_url, token: token.token, name });

  return (
    <div className="flex flex-col gap-4">
      <p className="flex gap-2 rounded-md border border-warning/40 bg-warning/10 px-4 py-3 text-sm">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden="true" />
        {t('agents.enroll.once')}
      </p>
      <LabelledCopy label={t('agents.enroll.token')} value={token.token} />
      <p className="text-sm text-muted-foreground">
        {t('agents.enroll.expires')} <RelativeTime datetime={token.expires_at} className="font-mono text-sm" />
      </p>
      {!token.hub_url && (
        <p className="rounded-md border border-border bg-background px-4 py-3 text-sm">{t('agents.enroll.hubUrlMissing')}</p>
      )}
      <LabelledCopy label={t('agents.enroll.snippet')} value={snippet} snippet />
      <div className="flex justify-end">
        <Button variant="default" onClick={onClose}>
          {t('agents.enroll.done')}
        </Button>
      </div>
    </div>
  );
}
