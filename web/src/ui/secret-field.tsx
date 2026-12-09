import type { ComponentProps, CSSProperties } from 'react';
import { useT } from '../i18n/useT.ts';
import { Field, Input, Textarea } from './field.tsx';

// Masks a textarea like a password input (WebKit and Blink; Firefox shows it).
const MASKED = { WebkitTextSecurity: 'disc' } as CSSProperties;

/**
 * SecretField is a write-only input: never prefilled, masked, and with
 * `isSet` it says a value is stored and that an empty field keeps it. The
 * caller omits an empty value from the request. Spread a react-hook-form
 * `register(...)` result (or value/onChange) into it. With `multiline` it is
 * a masked textarea, for secrets that span lines (a private key).
 */
export function SecretField({
  id,
  label,
  isSet,
  error,
  multiline = false,
  ...input
}: { id: string; label: string; isSet: boolean; error?: string | null; multiline?: boolean } & Omit<ComponentProps<'input'>, 'id' | 'type' | 'defaultValue'>) {
  const t = useT();
  return (
    <Field id={id} label={label} error={error} hint={isSet ? t('common.secretSet') : undefined}>
      {multiline ? (
        <Textarea id={id} mono autoComplete="off" spellCheck={false} style={MASKED} {...(input as ComponentProps<'textarea'>)} />
      ) : (
        <Input id={id} type="password" autoComplete="new-password" mono {...input} />
      )}
    </Field>
  );
}
