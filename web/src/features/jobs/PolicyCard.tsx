import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { policiesQuery, targetsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import { Badge, FormField, RelativeTime, SelectField } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';
import { retentionText } from './retentionText.ts';
import type { Job } from './sortJobs.ts';

function Detail({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs font-semibold text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

// The option of the default policy. A select reserves the empty value for
// "nothing chosen", and no policy id starts with a colon.
const DEFAULT_POLICY = ':default';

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
    <FormField id="job-policy" label={t('jobPage.policy.title')}>
      {(field) => (
        <SelectField
          {...field.attrs}
          value={job.policy_id ?? DEFAULT_POLICY}
          disabled={assign.isPending || !policies.data}
          onValueChange={(value) => assign.mutate(value === DEFAULT_POLICY ? null : value)}
          options={[
            { value: DEFAULT_POLICY, label: defaultName ? t('jobPage.policy.defaultOption', { name: defaultName }) : t('jobPage.policy.defaultOptionUnnamed') },
            ...(policies.data ?? []).map((p) => ({ value: p.id, label: p.name })),
          ]}
        />
      )}
    </FormField>
  );
}

/** PolicyCard: the policy that applies to the job (schedule, next run,
 *  targets, retention), and for admins the select that changes it. A failed
 *  load of the policies or targets shows a banner: without the policies the
 *  select stays disabled, and the targets and retention are missing. */
export function PolicyCard({ job }: { job: Job }) {
  const t = useT();
  const { isAdmin } = useSession();
  const policies = useQuery(policiesQuery);
  const targets = useQuery(targetsQuery);
  const effective = job.effective_policy;
  const detail = effective ? policies.data?.find((p) => p.id === effective.id) : undefined;
  const targetName = (id: string) => targets.data?.find((x) => x.id === id)?.name ?? id;

  return (
    <section className="flex flex-col gap-4 rounded-lg border border-border bg-card p-4">
      <h2 className="text-base font-semibold">{t('jobPage.policy.title')}</h2>
      <ErrorBanner error={policies.error ?? targets.error} />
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
          <Detail label={t('jobPage.policy.nextRun')}>{job.next_run_at ? <RelativeTime datetime={job.next_run_at} className="font-mono text-sm" /> : <span className="text-muted-foreground">{t('jobs.none')}</span>}</Detail>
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
                  <span className="text-muted-foreground">{t('jobs.none')}</span>
                )}
              </Detail>
              <Detail label={t('jobPage.policy.retention')}>{retentionText(detail.retention, t)}</Detail>
            </>
          )}
        </dl>
      ) : (
        <p className="text-sm text-muted-foreground">{t('jobPage.policy.none')}</p>
      )}
      {isAdmin && <PolicySelect job={job} agent={job.agent_id} />}
    </section>
  );
}
