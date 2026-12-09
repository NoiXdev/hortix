import type { UseFormRegister } from 'react-hook-form';
import { useT } from '../../i18n/useT.ts';
import { Field, Input } from '../../ui/field.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import type { Target, Values } from './targetModel.ts';

export interface FieldsProps {
  register: UseFormRegister<Values>;
  /** The message of a field: the client-side rule first, then the hub's. */
  error: (field: keyof Values, key?: string) => string | null;
  target?: Target;
}

/** S3Fields are the inputs of an S3 target. */
export function S3Fields({ register, error, target }: FieldsProps) {
  const t = useT();
  return (
    <>
      <div className="grid grid-cols-2 gap-4">
        <Field id="target-endpoint" label={t('targets.form.endpoint')} hint={t('targets.form.endpointHint')} error={error('endpoint', 's3.endpoint')}>
          <Input id="target-endpoint" mono {...register('endpoint')} />
        </Field>
        <Field id="target-region" label={t('targets.form.region')} error={error('region', 's3.region')}>
          <Input id="target-region" mono {...register('region')} />
        </Field>
        <Field id="target-bucket" label={t('targets.form.bucket')} error={error('bucket', 's3.bucket')}>
          <Input id="target-bucket" mono {...register('bucket')} />
        </Field>
        <Field id="target-prefix" label={t('targets.form.prefix')} error={error('prefix', 's3.prefix')}>
          <Input id="target-prefix" mono {...register('prefix')} />
        </Field>
        <SecretField
          id="target-access-key"
          label={t('targets.form.accessKey')}
          isSet={target?.s3?.access_key_set ?? false}
          error={error('access_key', 's3.access_key')}
          {...register('access_key')}
        />
        <SecretField
          id="target-secret-key"
          label={t('targets.form.secretKey')}
          isSet={target?.s3?.secret_key_set ?? false}
          error={error('secret_key', 's3.secret_key')}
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
    </>
  );
}
