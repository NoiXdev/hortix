import { useMemo } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import { channelsQuery, targetsQuery } from '../../api/queries.ts';
import type { components } from '../../api/schema';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import type { MessageKey, TFunction } from '../../i18n/types.ts';
import { Button, Checkbox, Dialog, FormField, Input, Label } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';

type Policy = components['schemas']['PolicyView'];

const KEEPS = ['keep_last', 'keep_daily', 'keep_weekly', 'keep_monthly'] as const;
type Keep = (typeof KEEPS)[number];
const KEEP_LABEL: Record<Keep, MessageKey> = {
  keep_last: 'policies.form.keepLast',
  keep_daily: 'policies.form.keepDaily',
  keep_weekly: 'policies.form.keepWeekly',
  keep_monthly: 'policies.form.keepMonthly',
};

// The retention fields hold text so an empty or half-typed number is caught
// here, not sent as 0.
function schema(t: TFunction) {
  const whole = z.string().trim().regex(/^\d+$/, t('policies.form.integer'));
  return z.object({
    name: z.string().trim().min(1, t('common.required')),
    schedule: z.string().trim().min(1, t('common.required')),
    target_ids: z.array(z.string()).min(1, t('policies.form.targetRequired')),
    channel_ids: z.array(z.string()),
    keep_last: whole,
    keep_daily: whole,
    keep_weekly: whole,
    keep_monthly: whole,
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

// The fields of a 422 the form renders an input for.
const FIELDS = ['name', 'schedule', 'targets', 'notifications', 'channel_ids', ...KEEPS.map((k) => `retention.${k}`)];

function defaults(p?: Policy): Values {
  return {
    name: p?.name ?? '',
    schedule: p?.schedule ?? '',
    target_ids: p?.target_ids ?? [],
    channel_ids: p?.channel_ids ?? [],
    keep_last: String(p?.retention.keep_last ?? 0),
    keep_daily: String(p?.retention.keep_daily ?? 0),
    keep_weekly: String(p?.retention.keep_weekly ?? 0),
    keep_monthly: String(p?.retention.keep_monthly ?? 0),
  };
}

// Every rule is sent, 0 included, so a rule set to 0 is explicit. The
// channels are sent only when the picker was changed: omitted keeps them on
// the hub, so a stale policies list can't undo channels changed elsewhere,
// and [] clears them.
function toBody(v: Values, channelsChanged: boolean): components['schemas']['PolicyBody'] {
  return {
    name: v.name,
    schedule: v.schedule,
    target_ids: v.target_ids,
    ...(channelsChanged ? { channel_ids: v.channel_ids } : {}),
    retention: { keep_last: Number(v.keep_last), keep_daily: Number(v.keep_daily), keep_weekly: Number(v.keep_weekly), keep_monthly: Number(v.keep_monthly) },
  };
}

/**
 * PolicyFormDialog creates (no `policy`) or edits a policy. The schedule is
 * a plain cron input: no client-side preview; the API's 422 shows at the
 * field. Targets are a checklist whose order is the upload order; notification
 * channels are an optional checklist. A refusal
 * keeps the dialog and its input.
 */
export function PolicyFormDialog({ policy, onClose }: { policy?: Policy; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const targets = useQuery(targetsQuery);
  const channels = useQuery(channelsQuery);
  const editing = policy !== undefined;
  const resolver = useMemo(() => zodResolver(schema(t)), [t]);
  const form = useForm<Values>({ resolver, defaultValues: defaults(policy) });
  const {
    handleSubmit,
    control,
    setValue,
    formState: { errors, isSubmitted, dirtyFields },
  } = form;
  const selected = useWatch({ control, name: 'target_ids' });
  const selectedChannels = useWatch({ control, name: 'channel_ids' });

  const save = useMutation({
    mutationFn: async (values: Values) => {
      const body = toBody(values, dirtyFields.channel_ids !== undefined);
      if (policy) await unwrap(api.PUT('/api/v1/policies/{id}', { params: { path: { id: policy.id } }, body }));
      else await unwrap(api.POST('/api/v1/policies', { body }));
    },
    onSuccess: async (_, values) => {
      await Promise.all(['policies', 'jobs', 'notifications'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));
      toast.success(t(editing ? 'policies.form.updated' : 'policies.form.created', { name: values.name }));
      onClose();
    },
  });

  const toggle = (id: string, on: boolean) =>
    setValue('target_ids', on ? [...selected, id] : selected.filter((x) => x !== id), { shouldValidate: isSubmitted, shouldDirty: true });

  const toggleChannel = (id: string, on: boolean) =>
    setValue('channel_ids', on ? [...selectedChannels, id] : selectedChannels.filter((x) => x !== id), { shouldDirty: true });

  const issues = fieldIssues(save.error, FIELDS);
  const apiField = (key: string): string | undefined => issues.fields[key];
  const targetsError = errors.target_ids?.message ?? apiField('targets');
  // The hub names a bad channel `notifications[i]` (config rules) or `channel_ids[i]` (request).
  const channelsError = apiField('notifications') ?? apiField('channel_ids');

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={policy ? t('policies.form.titleEdit', { name: policy.name }) : t('policies.form.titleNew')}
      persistent={save.isPending}
      hideClose={save.isPending}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {issues.unplaced && <ErrorBanner error={save.error} />}
        <FormField id="policy-name" label={t('policies.form.name')} error={errors.name?.message ?? apiField('name')}>
          {(field) => <Input {...field.attrs} autoFocus {...bindText(form, 'name')} />}
        </FormField>
        <FormField
          id="policy-schedule"
          label={t('policies.form.schedule')}
          hint={t('policies.form.scheduleHint')}
          error={errors.schedule?.message ?? apiField('schedule')}
        >
          {(field) => <Input {...field.attrs} className="font-mono" placeholder="0 3 * * *" {...bindText(form, 'schedule')} />}
        </FormField>
        <FormField id="policy-targets" label={t('policies.form.targets')} hint={t('policies.form.targetsHint')} error={targetsError}>
          {(field) => (
            <div role="group" {...field.attrs} className="flex flex-col gap-1.5">
              {targets.data?.length === 0 && <p className="text-sm text-muted-foreground">{t('policies.form.noTargets')}</p>}
              {targets.data?.map((target, i) => (
                <div key={target.id} className="flex items-center gap-2">
                  <Checkbox id={`policy-target-${i}`} value={selected.includes(target.id)} onValueChange={(on) => toggle(target.id, on)} />
                  <Label htmlFor={`policy-target-${i}`} className="font-normal">
                    {target.name}
                  </Label>
                </div>
              ))}
              {targets.error && <ErrorBanner error={targets.error} />}
            </div>
          )}
        </FormField>
        <FormField id="policy-channels" label={t('policies.form.channels')} hint={t('policies.form.channelsHint')} error={channelsError}>
          {(field) => (
            <div role="group" {...field.attrs} className="flex flex-col gap-1.5">
              {channels.data?.length === 0 && <p className="text-sm text-muted-foreground">{t('policies.form.noChannels')}</p>}
              {channels.data?.map((channel, i) => (
                <div key={channel.id} className="flex items-center gap-2">
                  <Checkbox id={`policy-channel-${i}`} value={selectedChannels.includes(channel.id)} onValueChange={(on) => toggleChannel(channel.id, on)} />
                  <Label htmlFor={`policy-channel-${i}`} className="font-normal">
                    {channel.name}
                  </Label>
                </div>
              ))}
              {channels.error && <ErrorBanner error={channels.error} />}
            </div>
          )}
        </FormField>
        <fieldset className="flex flex-col gap-1.5">
          <legend className="mb-1.5 text-sm font-medium">{t('policies.form.retention')}</legend>
          <div className="grid grid-cols-4 gap-3">
            {KEEPS.map((keep) => (
              <FormField key={keep} id={`policy-${keep}`} label={t(KEEP_LABEL[keep])} error={errors[keep]?.message ?? apiField(`retention.${keep}`)}>
                {(field) => <Input {...field.attrs} className="font-mono" type="number" min={0} step={1} {...bindText(form, keep)} />}
              </FormField>
            ))}
          </div>
          <span className="text-xs text-muted-foreground">{t('policies.form.retentionHint')}</span>
        </fieldset>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant="default" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
