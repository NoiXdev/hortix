import { useState, type ComponentProps } from 'react';
import { Eye, EyeOff } from 'lucide-react';
import { Button, FormField, Input, Textarea } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';
import { cn } from '../lib/cn.ts';

// Masks a textarea like a password input (WebKit and Blink; Firefox shows it).
// A class, not an inline style: jsdom drops the unknown property, so a class is testable.
const MASKED = '[-webkit-text-security:disc]';

type ControlProps = Omit<ComponentProps<typeof Input>, 'id' | 'type' | 'defaultValue' | 'size'>;

/**
 * SecretField is a write-only input: never prefilled, masked until the
 * reveal button is pressed, and with `isSet` it says a value is stored and
 * that an empty field keeps it. The caller omits an empty value from the
 * request. Spread `bindText(form, name)` (lib/formBinding.ts) or
 * value/onChange into it. With `multiline` it is a masked textarea, for
 * secrets that span lines (a private key). The value lives only in the
 * caller's form state; the field keeps nothing but whether it is revealed.
 *
 * A Brix FormField with a Brix Input or Textarea and a reveal Button; Brix
 * has no secret field of its own.
 */
export function SecretField({
  id,
  label,
  isSet,
  error,
  hint,
  multiline = false,
  className,
  ...control
}: { id: string; label: string; isSet: boolean; error?: string | null; hint?: string; multiline?: boolean } & ControlProps) {
  const t = useT();
  const [revealed, setRevealed] = useState(false);
  const note = [hint, isSet ? t('common.secretSet') : undefined].filter(Boolean).join(' ') || undefined;
  return (
    <FormField id={id} label={label} hint={note} error={error ?? undefined}>
      {(field) => (
        <div className={cn('flex gap-2', multiline ? 'items-start' : 'items-center')}>
          {multiline ? (
            <Textarea
              {...field.attrs}
              autoComplete="off"
              spellCheck={false}
              className={cn('font-mono', !revealed && MASKED, className)}
              {...(control as ComponentProps<typeof Textarea>)}
            />
          ) : (
            <Input
              {...field.attrs}
              type={revealed ? 'text' : 'password'}
              autoComplete={revealed ? 'off' : 'new-password'}
              spellCheck={false}
              className={cn('font-mono', className)}
              {...control}
            />
          )}
          <Button
            variant="outline"
            size="icon"
            tooltip
            aria-label={t('common.secretShow')}
            aria-pressed={revealed}
            aria-controls={field.id}
            onClick={() => setRevealed((on) => !on)}
          >
            {revealed ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
          </Button>
        </div>
      )}
    </FormField>
  );
}
