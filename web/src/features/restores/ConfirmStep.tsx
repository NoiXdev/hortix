import { useState } from 'react';
import { Link } from '@tanstack/react-router';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { Button, FormField, Input } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { RestoreStateBadge } from '../../ui/status.tsx';
import { KeyField } from './KeyField.tsx';
import { requestIssues } from './wizardModel.ts';

type RestoreView = components['schemas']['RestoreView'];

/** PlanList shows the host's plan lines verbatim, in their order. */
function PlanList({ label, items }: { label: string; items: readonly string[] }) {
  return (
    <section className="flex flex-col gap-1.5">
      <h3 className="text-sm font-semibold">{label}</h3>
      <ul aria-label={label} className="list-disc pl-5 font-mono text-sm">
        {items.map((item, i) => (
          // The host's lines may repeat; their order is their identity.
          <li key={i} className="break-all">
            {item}
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * ConfirmStep shows what the host planned and starts the restore. While
 * the host plans (the wizard polls every 2 s) it says so; a refused plan
 * request shows its error with "Plan again", a failed plan its error; both
 * offer Back. A planned restore shows the plan as the host wrote it (what
 * it restores, the containers it stops, what it skips), then asks for the job name, typed exactly
 * (Start stays disabled until it matches; the API compares exactly too),
 * and for the key when the hub does not keep its own or the API refused
 * the key. A 422 on the key or the confirmation is shown at that field,
 * anything else in a banner.
 */
export function ConfirmStep({
  job,
  host,
  restore,
  restoreError,
  planning,
  planError,
  starting,
  startError,
  keyValue,
  onKey,
  onBack,
  onRetry,
  onStart,
}: {
  job: string;
  host: string;
  restore: RestoreView | undefined;
  restoreError: unknown;
  planning: boolean;
  planError: unknown;
  starting: boolean;
  startError: unknown;
  keyValue: string;
  onKey: (key: string) => void;
  onBack: () => void;
  onRetry: () => void;
  onStart: (confirm: string) => void;
}) {
  const t = useT();
  const [confirm, setConfirm] = useState('');
  const planIssues = requestIssues(planError);
  const startIssues = requestIssues(startError);
  const back = <Button variant="outline" onClick={onBack}>{t('restores.wizard.previous')}</Button>;

  if (planError) {
    return (
      <div className="flex flex-col gap-4">
        <ErrorBanner error={planIssues.general} />
        {planIssues.key && <KeyField value={keyValue} onChange={onKey} error={planIssues.key} />}
        <div className="flex gap-2">
          {back}
          <Button variant="default" onClick={onRetry}>
            {t('restores.wizard.confirm.retry')}
          </Button>
        </div>
      </div>
    );
  }

  if (planning || !restore || restore.state === 'planning') {
    return (
      <div className="flex flex-col gap-4">
        <ErrorBanner error={restoreError} />
        <p role="status" className="text-sm text-muted-foreground">
          {t('restores.wizard.confirm.planning')}
        </p>
        <div>{back}</div>
      </div>
    );
  }

  if (restore.state === 'plan_failed') {
    return (
      <div className="flex flex-col gap-4">
        <p className="text-sm font-semibold">{t('restores.wizard.confirm.planFailed')}</p>
        {restore.error && <p className="rounded-md border border-border bg-card px-4 py-3 font-mono text-sm">{restore.error}</p>}
        <div>{back}</div>
      </div>
    );
  }

  if (restore.state !== 'planned') {
    return (
      <div className="flex items-center gap-3 text-sm">
        <RestoreStateBadge state={restore.state} />
        <Link to="/restores/$id" params={{ id: restore.id }} className="text-primary hover:underline">
          {t('restores.history.open')}
        </Link>
      </div>
    );
  }

  const askKey = !restore.hub_key_kept || startIssues.key !== null;
  const ready = confirm === job && !(askKey && keyValue === '');

  return (
    <form
      noValidate
      className="flex flex-col gap-5"
      onSubmit={(e) => {
        e.preventDefault();
        if (ready) onStart(confirm);
      }}
    >
      <ErrorBanner error={restoreError} />
      <PlanList label={t('restores.wizard.confirm.lines')} items={restore.plan?.lines ?? []} />
      <p className="rounded-md border border-warning/40 bg-warning/10 px-4 py-2 text-sm">{t('restores.wizard.confirm.warning', { host })}</p>
      {askKey && <KeyField value={keyValue} onChange={onKey} error={startIssues.key} />}
      <FormField id="restore-confirm" label={t('restores.wizard.confirm.job')} hint={t('restores.wizard.confirm.jobHint', { job })} error={startIssues.confirm ?? undefined}>
        {(field) => <Input {...field.attrs} className="font-mono" autoComplete="off" spellCheck={false} value={confirm} onChange={(e) => setConfirm(e.currentTarget.value)} />}
      </FormField>
      <ErrorBanner error={startIssues.general} />
      <div className="flex gap-2">
        {back}
        <Button type="submit" variant="destructive" disabled={!ready} loading={starting}>
          {t('restores.wizard.confirm.start')}
        </Button>
      </div>
    </form>
  );
}
