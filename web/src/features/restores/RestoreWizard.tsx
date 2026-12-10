import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearch } from '@tanstack/react-router';
import { api, unwrap } from '../../api/client.ts';
import { agentsQuery, archivesQuery, jobsQuery, restoreQuery, runQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { POLL_MS } from '../../lib/queryClient.ts';
import { cn } from '../../lib/cn.ts';
import { Button } from '../../ui/button.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { PageHeader } from '../../ui/page-header.tsx';
import { useToast } from '../../ui/toastContext.ts';
import { ArchiveStep } from './ArchiveStep.tsx';
import { ConfirmStep } from './ConfirmStep.tsx';
import { KeyField } from './KeyField.tsx';
import { restorePollMs } from './restoreState.ts';
import { SelectionStep } from './SelectionStep.tsx';
import { TargetStep } from './TargetStep.tsx';
import {
  archiveId,
  defaultHost,
  EVERYTHING,
  hostOptions,
  manifestEntries,
  needsKeyToPlan,
  preselect,
  selectionBody,
  selectionReady,
  STEPS,
  type Selection,
  type Step,
} from './wizardModel.ts';

const ROUTE = '/app/admin/jobs/$agent/$job/restore';

/**
 * RestoreWizard restores one of a job's archives, for admins, at
 * /jobs/$agent/$job/restore?archive&target: Archive → Selection → Target
 * host → Confirm. Leaving the target host step plans the restore (POST
 * /restores) and polls it every 2 s while the host plans; the confirm
 * step starts it (POST /restores/{id}/start) and opens /restores/$id.
 *
 * The key (pasted or uploaded) lives in this component's state only:
 * never in the URL, browser storage, a query key or a mutation's
 * variables (both mutations read it from this render and are dropped
 * from the cache once done, gcTime 0). It is cleared after a successful
 * start and goes with the component when the page is left.
 */
export function RestoreWizard() {
  const { agent, job } = useParams({ from: ROUTE });
  const search = useSearch({ from: ROUTE });
  const t = useT();
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const [step, setStep] = useState<Step>('archive');
  const [chosen, setChosen] = useState<string | null>(null);
  const [selection, setSelection] = useState<Selection>(EVERYTHING);
  const [host, setHost] = useState<string | null>(null);
  const [key, setKey] = useState('');
  const [restoreId, setRestoreId] = useState<string | null>(null);

  const archives = useQuery(archivesQuery(agent, job));
  const listing = archives.data?.archives ?? [];
  const pre = preselect(listing, search.archive, search.target);
  const archive = chosen !== null ? listing.find((a) => archiveId(a) === chosen) : pre.archive;
  const hubKeyKept = archives.data?.hub_key_kept ?? true;

  const runId = archive?.has_manifest ? archive.run_id : null;
  const run = useQuery({ ...runQuery(runId ?? ''), enabled: runId !== null });
  const restore = useQuery({
    ...restoreQuery(restoreId ?? ''),
    enabled: restoreId !== null,
    refetchInterval: (q) => restorePollMs(q.state.data?.state),
  });
  // The contents: the run's manifest, else what the host read when it
  // planned a restore of this archive.
  const planned = restore.data && archive && restore.data.archive_key === archive.key && restore.data.target_id === archive.target_id ? restore.data.entries : null;
  const entries = manifestEntries(run.data?.result?.manifest) ?? (planned?.length ? planned : null);

  const jobs = useQuery(jobsQuery());
  const agents = useQuery({ ...agentsQuery, refetchInterval: POLL_MS });
  const options = hostOptions(jobs.data ?? [], agents.data ?? [], job, agent);
  // An explicit choice stays chosen: when that host goes offline it shows
  // disabled with the reason and blocks planning, never silently becomes
  // the source host.
  const targetHost = host ?? defaultHost(options);
  const canPlan = options.some((o) => o.id === targetHost && !o.disabled);
  // The confirm step names the host the restore was planned on.
  const plannedOn = restore.data?.target_agent_id ?? '';
  const plannedHost = agents.data?.find((a) => a.id === plannedOn)?.name ?? plannedOn;

  const plan = useMutation({
    gcTime: 0,
    mutationFn: () => {
      if (!archive || !targetHost) throw new Error('the restore is not complete');
      return unwrap(
        api.POST('/api/v1/restores', {
          body: {
            source_agent: agent,
            job,
            archive_key: archive.key,
            target_id: archive.target_id,
            target_agent: targetHost,
            selection: selectionBody(selection, entries),
            ...(key ? { key } : {}),
          },
        }),
      );
    },
  });

  const start = useMutation({
    gcTime: 0,
    mutationFn: (confirm: string) =>
      unwrap(api.POST('/api/v1/restores/{id}/start', { params: { path: { id: restoreId ?? '' } }, body: { confirm, ...(key ? { key } : {}) } })),
    onSuccess: async (r) => {
      setKey('');
      toast.success(t('restores.wizard.confirm.started'));
      void queryClient.invalidateQueries({ queryKey: ['restores'] });
      await navigate({ to: '/restores/$id', params: { id: r.id } });
    },
  });

  const choose = (id: string) => {
    setChosen(id);
    setSelection(EVERYTHING);
  };
  const goPlan = () => {
    setRestoreId(null);
    start.reset();
    // Per call: only the newest plan request may set the restore id, so an
    // earlier one that answers late cannot replace it.
    plan.mutate(undefined, { onSuccess: ({ id }) => setRestoreId(id) });
    setStep('confirm');
  };
  const back = () => setStep(STEPS[Math.max(0, STEPS.indexOf(step) - 1)]);
  const nextOf = { archive: 'selection', selection: 'target' } as const;
  const canNext = step === 'archive' ? !!archive && !(needsKeyToPlan(hubKeyKept, archive) && key === '') : selectionReady(selection, entries);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <PageHeader title={t('restores.wizard.title', { job })} />
        <Link to="/jobs/$agent/$job" params={{ agent, job }} className="-mt-4 text-sm text-muted-foreground hover:text-primary">
          ← {t('restores.wizard.back', { job })}
        </Link>
      </div>

      <ol aria-label={t('restores.wizard.steps')} className="flex flex-wrap gap-2 text-sm">
        {STEPS.map((s, i) => (
          <li
            key={s}
            aria-current={s === step ? 'step' : undefined}
            className={cn('rounded-full border px-3 py-1', s === step ? 'border-primary text-foreground' : 'border-border text-muted-foreground')}
          >
            <span aria-hidden="true">{i + 1}. </span>
            {t(`restores.wizard.step.${s}`)}
          </li>
        ))}
      </ol>

      <ErrorBanner error={archives.error} />
      {(archives.data?.target_errors ?? []).map((f) => (
        <p key={f.target_id} className="rounded-md border border-warning/40 bg-warning/10 px-4 py-2 text-sm">
          {t('restores.archives.targetError', { target: f.target_name, error: f.error })}
        </p>
      ))}

      {!archives.data ? (
        !archives.error && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>
      ) : step === 'confirm' ? (
        <ConfirmStep
          job={job}
          host={plannedHost}
          restore={restore.data}
          restoreError={restore.error}
          planning={plan.isPending || plan.isIdle}
          planError={plan.error}
          starting={start.isPending}
          startError={start.error}
          keyValue={key}
          onKey={setKey}
          onBack={() => setStep('target')}
          onRetry={goPlan}
          onStart={(confirm) => start.mutate(confirm)}
        />
      ) : (
        <>
          {step === 'archive' && (
            <ArchiveStep
              archives={listing}
              archive={archive}
              requested={search.archive}
              notFound={chosen === null && pre.notFound}
              onChoose={choose}
              entries={entries}
              entriesLoading={run.isLoading}
              keyField={archive && needsKeyToPlan(hubKeyKept, archive) ? <KeyField value={key} onChange={setKey} /> : null}
            />
          )}
          {step === 'selection' && <SelectionStep entries={entries} value={selection} onChange={setSelection} />}
          {step === 'target' && (
            <>
              <ErrorBanner error={jobs.error ?? agents.error} />
              <TargetStep job={job} options={options} value={targetHost} onChange={setHost} />
            </>
          )}
          <div className="flex gap-2">
            {step !== 'archive' && <Button onClick={back}>{t('restores.wizard.previous')}</Button>}
            {step === 'target' ? (
              <Button variant="primary" disabled={!canPlan} onClick={goPlan}>
                {t('restores.wizard.plan')}
              </Button>
            ) : (
              <Button variant="primary" disabled={!canNext} onClick={() => setStep(nextOf[step])}>
                {t('restores.wizard.next')}
              </Button>
            )}
          </div>
        </>
      )}
    </div>
  );
}
