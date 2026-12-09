import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { policiesQuery, targetsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { cn } from '../../lib/cn.ts';
import { useSession } from '../../lib/session.ts';
import { Age } from '../../ui/age.tsx';
import { Badge } from '../../ui/badge.tsx';
import { Field } from '../../ui/field.tsx';
import { useToast } from '../../ui/toastContext.ts';
import type { Job } from './sortJobs.ts';

type Retention = { keep_last: number; keep_daily: number; keep_weekly: number; keep_monthly: number };

function retentionText(r: Retention, t: TFunction): string {
  const parts = [
    r.keep_last > 0 && t('jobPage.policy.keep.last', { n: r.keep_last }),
    r.keep_daily > 0 && t('jobPage.policy.keep.daily', { n: r.keep_daily }),
    r.keep_weekly > 0 && t('jobPage.policy.keep.weekly', { n: r.keep_weekly }),
    r.keep_monthly > 0 && t('jobPage.policy.keep.monthly', { n: r.keep_monthly }),
  ].filter(Boolean);
  return parts.length > 0 ? parts.join(', ') : t('jobPage.policy.retentionNone');
}

function Detail({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

/** PolicySelect assigns the job a policy; "Default policy (name)" clears the
 *  assignment (policy_id null). Admins only. */
function PolicySelect({ job, agent }: { job: Job; agent: string }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const policies = useQuery(policiesQuery);
  const defaultName = policies.data?.find((p) => p.default)?.name;
  const assign = useMutation({
    mutationFn: (policyId: string | null) =>
      unwrap(api.PUT('/api/v1/jobs/{agent}/{job}/policy', { params: { path: { agent, job: job.name } }, body: { policy_id: policyId } })),
    onSuccess: async () => {
      toast.success(t('jobPage.policy.assigned'));
      await Promise.all(['jobs', 'policies'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));
    },
    onError: (err) => toast.error(err),
  });
  return (
    <Field id="job-policy" label={t('jobPage.policy.title')}>
      <select
        id="job-policy"
        value={job.policy_id ?? ''}
        disabled={assign.isPending || !policies.data}
        onChange={(e) => assign.mutate(e.target.value || null)}
        className={cn('h-9 w-full rounded-md border border-border bg-ink px-3 text-sm text-text', 'focus-visible:border-accent focus-visible:outline-none disabled:opacity-50')}
      >
        <option value="">{defaultName ? t('jobPage.policy.defaultOption', { name: defaultName }) : t('jobPage.policy.defaultOptionUnnamed')}</option>
        {policies.data?.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** PolicyCard: the policy that applies to the job (schedule, next run,
 *  targets, retention), and for admins the select that changes it. */
export function PolicyCard({ job }: { job: Job }) {
  const t = useT();
  const { isAdmin } = useSession();
  const policies = useQuery(policiesQuery);
  const targets = useQuery(targetsQuery);
  const effective = job.effective_policy;
  const detail = effective ? policies.data?.find((p) => p.id === effective.id) : undefined;
  const targetName = (id: string) => targets.data?.find((x) => x.id === id)?.name ?? id;

  return (
    <section className="flex flex-col gap-4 rounded-lg border border-border bg-surface p-4">
      <h2 className="text-base font-semibold">{t('jobPage.policy.title')}</h2>
      {effective ? (
        <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <Detail label={t('jobPage.policy.title')}>
            <span className="inline-flex items-center gap-2">
              {effective.name}
              {effective.is_default && <Badge>{t('jobPage.policy.default')}</Badge>}
            </span>
          </Detail>
          <Detail label={t('jobPage.policy.schedule')}>
            <span className="font-mono">{effective.schedule}</span>
          </Detail>
          <Detail label={t('jobPage.policy.nextRun')}>{job.next_run_at ? <Age date={job.next_run_at} /> : <span className="text-muted">{t('jobs.none')}</span>}</Detail>
          {detail && (
            <>
              <Detail label={t('jobPage.policy.targets')}>
                {detail.target_ids && detail.target_ids.length > 0 ? (
                  <ul className="flex flex-col gap-0.5">
                    {detail.target_ids.map((id) => (
                      <li key={id}>{targetName(id)}</li>
                    ))}
                  </ul>
                ) : (
                  <span className="text-muted">{t('jobs.none')}</span>
                )}
              </Detail>
              <Detail label={t('jobPage.policy.retention')}>{retentionText(detail.retention, t)}</Detail>
            </>
          )}
        </dl>
      ) : (
        <p className="text-sm text-muted">{t('jobPage.policy.none')}</p>
      )}
      {isAdmin && <PolicySelect job={job} agent={job.agent_id} />}
    </section>
  );
}
