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
import { S3Fields } from './S3Fields.tsx';
import { SFTPFields } from './SFTPFields.tsx';
import { FIELDS, defaults, kindOf, schema, toBody, type Kind, type Target, type Values } from './targetModel.ts';

/**
 * TargetFormDialog creates (no `target`) or edits an S3 or SFTP target. The
 * type is chosen on create and fixed afterwards. The secret fields are never
 * prefilled; a stored one shows as "set" and an empty field
 * keeps it. A refusal stays in the dialog: field messages next to their
 * field, anything else in a banner, and the input is kept. The save
 * mutation is dropped from the cache as soon as the dialog closes (gcTime
 * 0), so the keys in its variables do not linger.
 */
export function TargetFormDialog({ target, onClose }: { target?: Target; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const editing = target !== undefined;
  // The rules follow the type chosen in the form.
  const resolver = useMemo<Resolver<Values>>(
    () => (values, context, options) => (zodResolver(schema(t, editing, values.type)) as unknown as Resolver<Values>)(values, context, options),
    [t, editing],
  );
  const {
    register,
    handleSubmit,
    control,
    formState: { errors },
  } = useForm<Values>({ resolver, defaultValues: defaults(target) });

  const save = useMutation({
    gcTime: 0,
    mutationFn: async (values: Values) => {
      const body = toBody(values);
      if (target) await unwrap(api.PUT('/api/v1/targets/{id}', { params: { path: { id: target.id } }, body }));
      else await unwrap(api.POST('/api/v1/targets', { body }));
    },
    onSuccess: async (_, values) => {
      await Promise.all(['targets', 'policies'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));
      toast.success(t(editing ? 'targets.form.updated' : 'targets.form.created', { name: values.name }));
      onClose();
    },
  });

  const kind: Kind = useWatch({ control, name: 'type' });
  const issues = fieldIssues(save.error, FIELDS);
  const fieldError = (field: keyof Values, key = field as string) => errors[field]?.message ?? issues.fields[key] ?? null;

  return (
    <Dialog
      open
      onClose={onClose}
      size="wide"
      dismissible={!save.isPending}
      title={editing ? t('targets.form.titleEdit', { name: target.name }) : t('targets.form.titleNew')}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {issues.unplaced && <ErrorBanner error={save.error} />}
        <Field id="target-name" label={t('targets.form.name')} error={fieldError('name')}>
          <Input id="target-name" autoFocus {...register('name')} />
        </Field>
        {editing ? (
          <div className="flex items-center gap-2 text-sm">
            <span className="font-medium">{t('targets.form.type')}</span>
            <Badge>{t(`targets.type.${kindOf(target)}`)}</Badge>
          </div>
        ) : (
          <Field id="target-type" label={t('targets.form.type')}>
            <Select id="target-type" {...register('type')}>
              <option value="s3">{t('targets.type.s3')}</option>
              <option value="sftp">{t('targets.type.sftp')}</option>
            </Select>
          </Field>
        )}
        {kind === 'sftp' ? <SFTPFields register={register} error={fieldError} target={target} /> : <S3Fields register={register} error={fieldError} target={target} />}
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
