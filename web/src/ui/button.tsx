import type { ComponentProps } from 'react';
import { LoaderCircle } from 'lucide-react';
import { buttonClass, type ButtonVariant } from './buttonStyles.ts';

export interface ButtonProps extends ComponentProps<'button'> {
  variant?: ButtonVariant;
  /** Shows a spinner and disables the button while a request runs, so a
   *  second click cannot send it again. */
  busy?: boolean;
}

/** Button; `type` defaults to "button", pass `type="submit"` in a form. */
export function Button({ variant = 'default', busy = false, className, disabled, children, type = 'button', ...props }: ButtonProps) {
  return (
    <button type={type} className={buttonClass(variant, className)} disabled={disabled || busy} aria-busy={busy || undefined} {...props}>
      {busy && <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />}
      {children}
    </button>
  );
}
