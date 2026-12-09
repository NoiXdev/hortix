import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { Button } from '../../ui/button.tsx';
import { Dialog } from '../../ui/dialog.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { Field, Input } from '../../ui/field.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import { useToast } from '../../ui/toastContext.ts';

type Target = components['schemas']['TargetView'];
type Body = components['schemas']['TargetBody'];

// The keys are required on create; on edit an empty field keeps the stored one.
function schema(t: TFunction, editing: boolean) {
  const required = t('common.required');
  return z.object({
    name: z.string().trim().min(1, required),
    endpoint: z.string().trim(),
    region: z.string().trim(),
    bucket: z.string().trim().min(1, required),
    prefix: z.string().trim(),
    path_style: z.boolean(),
    insecure: z.boolean(),
    access_key: editing ? z.string() : z.string().min(1, required),
    secret_key: editing ? z.string() : z.string().min(1, required),
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

// The fields of a 422 the form renders an input for.
const FIELDS = ['name', 's3.endpoint', 's3.region', 's3.bucket', 's3.prefix', 's3.access_key', 's3.secret_key'];

// Secrets are write-only: an empty one is left out, so the hub keeps it.
function toBody(v: Values): Body {
  return {
    name: v.name,
    type: 's3',
    s3: {
      endpoint: v.endpoint,
      region: v.region,
      bucket: v.bucket,
      prefix: v.prefix,
      path_style: v.path_style,
      insecure: v.insecure,
      ...(v.access_key ? { access_key: v.access_key } : {}),
      ...(v.secret_key ? { secret_key: v.secret_key } : {}),
    },
  };
}

function defaults(target?: Target): Values {
  return {
    name: target?.name ?? '',
    endpoint: target?.s3?.endpoint ?? '',
    region: target?.s3?.region ?? '',
    bucket: target?.s3?.bucket ?? '',
    prefix: target?.s3?.prefix ?? '',
    path_style: target?.s3?.path_style ?? false,
    insecure: target?.s3?.insecure ?? false,
    access_key: '',
    secret_key: '',
  };
}

/**
 * TargetFormDialog creates (no `target`) or edits an S3 target. The secret
 * fields are never prefilled; a stored one shows as "set" and an empty field
 * keeps it. A refusal stays in the dialog: field messages next to their
 * field, anything else in a banner, and the input is kept. The save
 * mutation is dropped from the cache as soon as the dialog closes (gcTime
 * 0), so the S3 keys in its variables do not linger.
 */
export function TargetFormDialog({ target, onClose }: { target?: Target; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const editing = target !== undefined;
  const resolver = useMemo(() => zodResolver(schema(t, editing)), [t, editing]);
  const {
    register,
    handleSubmit,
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
        <div className="grid grid-cols-2 gap-4">
          <Field id="target-endpoint" label={t('targets.form.endpoint')} hint={t('targets.form.endpointHint')} error={fieldError('endpoint', 's3.endpoint')}>
            <Input id="target-endpoint" mono {...register('endpoint')} />
          </Field>
          <Field id="target-region" label={t('targets.form.region')} error={fieldError('region', 's3.region')}>
            <Input id="target-region" mono {...register('region')} />
          </Field>
          <Field id="target-bucket" label={t('targets.form.bucket')} error={fieldError('bucket', 's3.bucket')}>
            <Input id="target-bucket" mono {...register('bucket')} />
          </Field>
          <Field id="target-prefix" label={t('targets.form.prefix')} error={fieldError('prefix', 's3.prefix')}>
            <Input id="target-prefix" mono {...register('prefix')} />
          </Field>
          <SecretField
            id="target-access-key"
            label={t('targets.form.accessKey')}
            isSet={target?.s3?.access_key_set ?? false}
            error={fieldError('access_key', 's3.access_key')}
            {...register('access_key')}
          />
          <SecretField
            id="target-secret-key"
            label={t('targets.form.secretKey')}
            isSet={target?.s3?.secret_key_set ?? false}
            error={fieldError('secret_key', 's3.secret_key')}
            {...register('secret_key')}
          />
        </div>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" {...register('path_style')} />
          {t('targets.form.pathStyle')}
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" {...register('insecure')} />
          {t('targets.form.insecure')}
        </label>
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
