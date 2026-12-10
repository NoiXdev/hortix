import { useMemo } from 'react';
import { useForm, useWatch, type Resolver } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import { useT } from '../../i18n/useT.ts';
import { Badge } from '../../ui/badge.tsx';
import { Button } from '../../ui/button.tsx';
import { Dialog } from '../../ui/dialog.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { Field, Input, Select } from '../../ui/field.tsx';
import { useToast } from '../../ui/toastContext.ts';
import { EmailFields, WebhookFields } from './ChannelFields.tsx';
import { EVENT_KINDS, FIELDS, defaults, kindOf, schema, toBody, type Channel, type EventKind, type Kind, type Values } from './channelModel.ts';

/**
 * ChannelFormDialog creates (no `channel`) or edits an e-mail or webhook
 * channel. The type is chosen on create and fixed afterwards. The password
 * and the signing secret are never prefilled; a stored one shows as "set"
 * and an empty field keeps it. All events checked is sent as `events: []`.
 * A refusal stays in the dialog, with the input. The save mutation is
 * dropped from the cache as soon as the dialog closes (gcTime 0), so the
 * secrets in its variables do not linger.
 */
export function ChannelFormDialog({ channel, onClose }: { channel?: Channel; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const editing = channel !== undefined;
  // The rules follow the type chosen in the form.
  const resolver = useMemo<Resolver<Values>>(
    () => (values, context, options) => (zodResolver(schema(t, values.type)) as unknown as Resolver<Values>)(values, context, options),
    [t],
  );
  const {
    register,
    handleSubmit,
    control,
    setValue,
    formState: { errors, isSubmitted },
  } = useForm<Values>({ resolver, defaultValues: defaults(channel) });

  const save = useMutation({
    gcTime: 0,
    mutationFn: async (values: Values) => {
      const body = toBody(values);
      if (channel) await unwrap(api.PUT('/api/v1/notifications/{id}', { params: { path: { id: channel.id } }, body }));
      else await unwrap(api.POST('/api/v1/notifications', { body }));
    },
    onSuccess: async (_, values) => {
      await queryClient.invalidateQueries({ queryKey: ['notifications'] });
      toast.success(t(editing ? 'notifications.form.updated' : 'notifications.form.created', { name: values.name }));
      onClose();
    },
  });

  const kind: Kind = useWatch({ control, name: 'type' });
  const security = useWatch({ control, name: 'security' });
  const selected = useWatch({ control, name: 'events' });
  const issues = fieldIssues(save.error, FIELDS);
  const fieldError = (field: keyof Values, key = field as string) => errors[field]?.message ?? issues.fields[key] ?? null;
  const toggle = (event: EventKind, on: boolean) =>
    setValue('events', on ? [...selected, event] : selected.filter((e) => e !== event), { shouldValidate: isSubmitted, shouldDirty: true });
  const eventsError = fieldError('events');

  return (
    <Dialog
      open
      onClose={onClose}
      size="wide"
      dismissible={!save.isPending}
      title={editing ? t('notifications.form.titleEdit', { name: channel.name }) : t('notifications.form.titleNew')}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {issues.unplaced && <ErrorBanner error={save.error} />}
        <Field id="channel-name" label={t('notifications.form.name')} error={fieldError('name')}>
          <Input id="channel-name" autoFocus {...register('name')} />
        </Field>
        <div className="grid grid-cols-2 gap-4">
          {editing ? (
            <div className="flex items-center gap-2 text-sm">
              <span className="font-medium">{t('notifications.form.type')}</span>
              <Badge>{t(`notifications.type.${kindOf(channel)}`)}</Badge>
            </div>
          ) : (
            <Field id="channel-type" label={t('notifications.form.type')}>
              <Select id="channel-type" {...register('type')}>
                <option value="email">{t('notifications.type.email')}</option>
                <option value="webhook">{t('notifications.type.webhook')}</option>
              </Select>
            </Field>
          )}
          <Field id="channel-language" label={t('notifications.form.language')} hint={t('notifications.form.languageHint')} error={fieldError('language')}>
            <Select id="channel-language" {...register('language')}>
              <option value="en">{t('notifications.language.en')}</option>
              <option value="de">{t('notifications.language.de')}</option>
            </Select>
          </Field>
        </div>
        {kind === 'webhook' ? (
          <WebhookFields register={register} error={fieldError} channel={channel} />
        ) : (
          <EmailFields register={register} error={fieldError} channel={channel} security={security} />
        )}
        <fieldset className="flex flex-col gap-1.5">
          <legend className="mb-1.5 text-sm font-medium">{t('notifications.form.events')}</legend>
          {EVENT_KINDS.map((event) => (
            <label key={event} className="flex items-center gap-2 text-sm">
              <input type="checkbox" checked={selected.includes(event)} onChange={(e) => toggle(event, e.target.checked)} />
              {t(`notifications.eventKind.${event}`)}
            </label>
          ))}
          {eventsError ? (
            <span role="alert" className="text-xs text-destructive">
              {eventsError}
            </span>
          ) : (
            <span className="text-xs text-muted-foreground">{t('notifications.form.eventsHint')}</span>
          )}
        </fieldset>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant="primary" busy={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
