import type { ComponentProps } from 'react';
import { useT } from '../i18n/useT.ts';
import { Field, Input } from './field.tsx';

/**
 * SecretField is a write-only input: never prefilled, masked, and with
 * `isSet` it says a value is stored and that an empty field keeps it. The
 * caller omits an empty value from the request. Spread a react-hook-form
 * `register(...)` result (or value/onChange) into it.
 */
export function SecretField({
  id,
  label,
  isSet,
  error,
  ...input
}: { id: string; label: string; isSet: boolean; error?: string | null } & Omit<ComponentProps<'input'>, 'id' | 'type' | 'defaultValue'>) {
  const t = useT();
  return (
    <Field id={id} label={label} error={error} hint={isSet ? t('common.secretSet') : undefined}>
      <Input id={id} type="password" autoComplete="new-password" mono {...input} />
    </Field>
  );
}
