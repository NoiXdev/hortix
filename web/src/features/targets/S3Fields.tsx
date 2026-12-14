import { Controller, type UseFormReturn } from 'react-hook-form';
import { Checkbox, FormField, Input, Label } from '@noix-dev/brix-react';
import { useT } from '../../i18n/useT.ts';
import { bindText } from '../../lib/formBinding.ts';
import { SecretField } from '../../ui/secret-field.tsx';
import type { Target, Values } from './targetModel.ts';

export interface FieldsProps {
  form: UseFormReturn<Values>;
  /** The message of a field: the client-side rule first, then the hub's. */
  error: (field: keyof Values, key?: string) => string | undefined;
  target?: Target;
}

/** S3Fields are the inputs of an S3 target. */
export function S3Fields({ form, error, target }: FieldsProps) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <FormField id="target-endpoint" label={t('targets.form.endpoint')} hint={t('targets.form.endpointHint')} error={error('endpoint', 's3.endpoint')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'endpoint')} />}
        </FormField>
        <FormField id="target-region" label={t('targets.form.region')} error={error('region', 's3.region')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'region')} />}
        </FormField>
        <FormField id="target-bucket" label={t('targets.form.bucket')} error={error('bucket', 's3.bucket')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'bucket')} />}
        </FormField>
        <FormField id="target-prefix" label={t('targets.form.prefix')} error={error('prefix', 's3.prefix')}>
          {(field) => <Input {...field.attrs} className="font-mono" {...bindText(form, 'prefix')} />}
        </FormField>
        <SecretField
          id="target-access-key"
          label={t('targets.form.accessKey')}
          isSet={target?.s3?.access_key_set ?? false}
          error={error('access_key', 's3.access_key')}
          {...bindText(form, 'access_key')}
        />
        <SecretField
          id="target-secret-key"
          label={t('targets.form.secretKey')}
          isSet={target?.s3?.secret_key_set ?? false}
          error={error('secret_key', 's3.secret_key')}
          {...bindText(form, 'secret_key')}
        />
      </div>
      {(['path_style', 'insecure'] as const).map((name) => (
        <Controller
          key={name}
          control={form.control}
          name={name}
          render={({ field }) => (
            <div className="flex items-center gap-2">
              <Checkbox id={`target-${name}`} ref={field.ref} name={field.name} value={field.value} onValueChange={field.onChange} onBlur={field.onBlur} />
              <Label htmlFor={`target-${name}`} className="font-normal">
                {t(name === 'path_style' ? 'targets.form.pathStyle' : 'targets.form.insecure')}
              </Label>
            </div>
          )}
        />
      ))}
    </>
  );
}
