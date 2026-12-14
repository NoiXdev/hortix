import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { policiesQuery, targetsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useSession } from '../../lib/session.ts';
import type { ReactNode } from 'react';
import { Badge, DescriptionList, FormField, RelativeTime, Section, SectionContent, SectionHeader, SectionTitle, SelectField, type DescriptionItem } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';
import { retentionText } from './retentionText.ts';
import type { Job } from './sortJobs.ts';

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

  // The facts as text where they are text; the rest drawn by the list's
  // `value` render prop, by key.
  const items: DescriptionItem[] = effective
    ? [
        { key: 'policy', label: t('jobPage.policy.title'), value: effective.name },
        { key: 'schedule', label: t('jobPage.policy.schedule'), value: effective.schedule },
        { key: 'nextRun', label: t('jobPage.policy.nextRun'), value: t('jobs.none') },
        ...(detail
          ? [
              { key: 'targets', label: t('jobPage.policy.targets'), value: t('jobs.none') },
              { key: 'retention', label: t('jobPage.policy.retention'), value: retentionText(detail.retention, t) },
            ]
          : []),
      ]
    : [];
  const targetIds = detail?.target_ids ?? [];
  const drawn: Record<string, ReactNode> = {
    policy: effective?.is_default ? (
      <span className="inline-flex items-center gap-2">
        {effective.name}
        <Badge>{t('jobPage.policy.default')}</Badge>
      </span>
    ) : undefined,
    // A cron expression wraps rather than being cut.
    schedule: effective ? <span className="font-mono break-all">{effective.schedule}</span> : undefined,
    nextRun: job.next_run_at ? <RelativeTime datetime={job.next_run_at} className="font-mono text-sm" /> : undefined,
    targets:
      targetIds.length > 0 ? (
        <ul className="flex flex-col gap-0.5">
          {targetIds.map((id) => (
            <li key={id}>{targetName(id)}</li>
          ))}
        </ul>
      ) : undefined,
  };

  return (
    <Section region>
      <SectionHeader>
        <SectionTitle as="h2">{t('jobPage.policy.title')}</SectionTitle>
      </SectionHeader>
      <SectionContent className="flex flex-col gap-4">
        <ErrorBanner error={policies.error ?? targets.error} />
        {effective ? (
          <DescriptionList columns={3} items={items} value={(item) => drawn[item.key ?? '']} />
        ) : (
          <p className="text-muted-foreground">{t('jobPage.policy.none')}</p>
        )}
        {isAdmin && <PolicySelect job={job} agent={job.agent_id} />}
      </SectionContent>
    </Section>
  );
}
