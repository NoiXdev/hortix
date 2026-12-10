import { cn } from '../lib/cn.ts';

export type ButtonVariant = 'primary' | 'default' | 'ghost' | 'danger';

const VARIANT: Record<ButtonVariant, string> = {
  // Gold is the brand accent: the one primary action of a view.
  primary: 'bg-primary text-background hover:bg-brand-dark',
  default: 'border border-border bg-card text-foreground hover:border-muted-foreground',
  ghost: 'text-foreground hover:bg-card',
  danger: 'border border-destructive/40 text-destructive hover:bg-destructive/10',
};

/** buttonClass is the look of a Button, for an element that must stay
 *  something else (a router Link styled as a button). */
export function buttonClass(variant: ButtonVariant = 'default', className?: string): string {
  return cn(
    'inline-flex h-9 items-center justify-center gap-2 rounded-md px-3.5 text-sm font-semibold transition-colors',
    'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:pointer-events-none disabled:opacity-50',
    VARIANT[variant],
    className,
  );
}
