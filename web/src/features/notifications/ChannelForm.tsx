import { useMemo } from 'react';
import { Controller, useForm, useWatch, type Resolver } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import { bindText } from '../../lib/formBinding.ts';
import { useT } from '../../i18n/useT.ts';
import { Badge, Button, Checkbox, Dialog, FormField, Input, Label, SelectField } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { useToast } from '../../lib/toast.ts';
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
  const form = useForm<Values>({ resolver, defaultValues: defaults(channel) });
  const {
    handleSubmit,
    control,
    setValue,
    formState: { errors, isSubmitted },
  } = form;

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
  const fieldError = (field: keyof Values, key = field as string) => errors[field]?.message ?? issues.fields[key];
  const toggle = (event: EventKind, on: boolean) =>
    setValue('events', on ? [...selected, event] : selected.filter((e) => e !== event), { shouldValidate: isSubmitted, shouldDirty: true });
  const eventsError = fieldError('events');

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={editing ? t('notifications.form.titleEdit', { name: channel.name }) : t('notifications.form.titleNew')}
      persistent={save.isPending}
      hideClose={save.isPending}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {issues.unplaced && <ErrorBanner error={save.error} />}
        <FormField id="channel-name" label={t('notifications.form.name')} error={fieldError('name')}>
          {(field) => <Input {...field.attrs} autoFocus {...bindText(form, 'name')} />}
        </FormField>
        <div className="grid grid-cols-2 gap-4">
          {editing ? (
            <div className="flex items-center gap-2 text-sm">
              <span className="font-medium">{t('notifications.form.type')}</span>
              <Badge>{t(`notifications.type.${kindOf(channel)}`)}</Badge>
            </div>
          ) : (
            <Controller
              control={control}
              name="type"
              render={({ field: choice }) => (
                <FormField id="channel-type" label={t('notifications.form.type')}>
                  {(field) => (
                    <SelectField
                      {...field.attrs}
                      ref={choice.ref}
                      name={choice.name}
                      value={choice.value}
                      onValueChange={choice.onChange}
                      onBlur={choice.onBlur}
                      options={[
                        { value: 'email', label: t('notifications.type.email') },
                        { value: 'webhook', label: t('notifications.type.webhook') },
                      ]}
                    />
                  )}
                </FormField>
              )}
            />
          )}
          <Controller
            control={control}
            name="language"
            render={({ field: choice }) => (
              <FormField id="channel-language" label={t('notifications.form.language')} hint={t('notifications.form.languageHint')} error={fieldError('language')}>
                {(field) => (
                  <SelectField
                    {...field.attrs}
                    ref={choice.ref}
                    name={choice.name}
                    value={choice.value}
                    onValueChange={choice.onChange}
                    onBlur={choice.onBlur}
                    options={[
                      { value: 'en', label: t('notifications.language.en') },
                      { value: 'de', label: t('notifications.language.de') },
                    ]}
                  />
                )}
              </FormField>
            )}
          />
        </div>
        {kind === 'webhook' ? (
          <WebhookFields form={form} error={fieldError} channel={channel} />
        ) : (
          <EmailFields form={form} error={fieldError} channel={channel} security={security} />
        )}
        <FormField id="channel-events" label={t('notifications.form.events')} hint={t('notifications.form.eventsHint')} error={eventsError}>
          {(field) => (
            <div role="group" {...field.attrs} className="flex flex-col gap-1.5">
              {EVENT_KINDS.map((event) => (
                <div key={event} className="flex items-center gap-2">
                  <Checkbox id={`channel-event-${event}`} value={selected.includes(event)} onValueChange={(on) => toggle(event, on)} />
                  <Label htmlFor={`channel-event-${event}`} className="font-normal">
                    {t(`notifications.eventKind.${event}`)}
                  </Label>
                </div>
              ))}
            </div>
          )}
        </FormField>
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
