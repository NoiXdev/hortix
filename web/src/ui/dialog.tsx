import { useEffect, useId, useRef, type ReactNode } from 'react';
import { cn } from '../lib/cn.ts';

export interface DialogProps {
  open: boolean;
  onClose: () => void;
  title: string;
  children: ReactNode;
  size?: 'default' | 'wide';
  /** false asks the browser not to close the dialog on Escape, e.g. while a
   *  request it started runs. A request, not a guarantee: some browsers
   *  still close on a repeated Escape, so nothing that must survive (a
   *  one-time secret) may depend on it; keep such values copyable until the
   *  owner closes the dialog. */
  dismissible?: boolean;
}

const SIZE: Record<NonNullable<DialogProps['size']>, string> = {
  default: 'w-[480px]',
  wide: 'w-[720px]',
};

/**
 * Dialog wraps the native <dialog> (showModal/close): focus trap, Escape
 * and backdrop come from the browser. The title names the dialog, so it is
 * found with `getByRole('dialog', { name })`. Content unmounts when the
 * dialog closes, so state inside it (a one-time secret) is gone with it.
 */
export function Dialog({ open, onClose, title, children, size = 'default', dismissible = true }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (open && !el.open) el.showModal();
    if (!open && el.open) el.close();
  }, [open]);

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      // Only this dialog's own events: React bubbles them from nested dialogs.
      onClose={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      onCancel={(e) => {
        if (e.target === e.currentTarget && !dismissible) e.preventDefault();
      }}
      // m-auto: Tailwind's preflight resets the margin a native dialog
      // centres itself with.
      className={cn(SIZE[size], 'm-auto max-w-[92vw] rounded-lg border border-border bg-surface p-0 text-text backdrop:bg-black/60')}
    >
      {open && (
        <>
          <h2 id={titleId} className="border-b border-border px-5 py-4 text-base font-semibold">
            {title}
          </h2>
          <div className="p-5">{children}</div>
        </>
      )}
    </dialog>
  );
}
