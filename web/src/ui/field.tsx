import { Children, cloneElement, isValidElement, type ComponentProps, type ReactElement, type ReactNode } from 'react';
import { cn } from '../lib/cn.ts';

interface ControlProps {
  id?: string;
  'aria-describedby'?: string;
  'aria-invalid'?: boolean;
}

/**
 * Field is a labelled form control with a hint or an error below it. The
 * child whose `id` is the field's gets `aria-describedby` and, with an
 * error, `aria-invalid`; the error is announced (role="alert").
 */
export function Field({ id, label, hint, error, children }: { id: string; label: string; hint?: ReactNode; error?: string | null; children: ReactNode }) {
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = error ? errorId : hint ? hintId : undefined;
  const controls = Children.map(children, (child) => {
    if (!isValidElement<ControlProps>(child) || child.props.id !== id) return child;
    const extra: ControlProps = {};
    if (describedBy) extra['aria-describedby'] = describedBy;
    if (error) extra['aria-invalid'] = true;
    return cloneElement(child as ReactElement<ControlProps>, extra);
  });
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium text-foreground">
        {label}
      </label>
      {controls}
      {error ? (
        <span id={errorId} role="alert" className="text-xs text-destructive">
          {error}
        </span>
      ) : (
        hint && (
          <span id={hintId} className="text-xs text-muted-foreground">
            {hint}
          </span>
        )
      )}
    </div>
  );
}

/** Input is the text input of every form; `mono` for ids, tokens and codes. */
export function Input({ className, mono = false, ...props }: ComponentProps<'input'> & { mono?: boolean }) {
  return (
    <input
      className={cn(
        'h-9 w-full rounded-md border border-border bg-background px-3 text-sm text-foreground placeholder:text-muted-foreground',
        'focus-visible:border-primary focus-visible:outline-none aria-invalid:border-destructive disabled:opacity-50',
        mono && 'font-mono',
        className,
      )}
      {...props}
    />
  );
}

/** Textarea is the multi-line input of a form, in the look of Input. */
export function Textarea({ className, mono = false, ...props }: ComponentProps<'textarea'> & { mono?: boolean }) {
  return (
    <textarea
      className={cn(
        'min-h-24 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground',
        'focus-visible:border-primary focus-visible:outline-none aria-invalid:border-destructive disabled:opacity-50',
        mono && 'font-mono',
        className,
      )}
      {...props}
    />
  );
}

/** Select is the native select of a form, in the look of Input. */
export function Select({ className, ...props }: ComponentProps<'select'>) {
  return (
    <select
      className={cn(
        'h-9 w-full rounded-md border border-border bg-background px-3 text-sm text-foreground',
        'focus-visible:border-primary focus-visible:outline-none aria-invalid:border-destructive disabled:opacity-50',
        className,
      )}
      {...props}
    />
  );
}
