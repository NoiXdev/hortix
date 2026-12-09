import { cn } from '../lib/cn.ts';

export type ButtonVariant = 'primary' | 'default' | 'ghost' | 'danger';

const VARIANT: Record<ButtonVariant, string> = {
  // Gold is the brand accent: the one primary action of a view.
  primary: 'bg-accent text-ink hover:bg-accent-dim',
  default: 'border border-border bg-surface text-text hover:border-muted',
  ghost: 'text-text hover:bg-surface',
  danger: 'border border-fail/40 text-fail hover:bg-fail/10',
};

/** buttonClass is the look of a Button, for an element that must stay
 *  something else (a router Link styled as a button). */
export function buttonClass(variant: ButtonVariant = 'default', className?: string): string {
  return cn(
    'inline-flex h-9 items-center justify-center gap-2 rounded-md px-3.5 text-sm font-semibold transition-colors',
    'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:pointer-events-none disabled:opacity-50',
    VARIANT[variant],
    className,
  );
}
