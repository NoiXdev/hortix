import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { PortalTargetProvider } from '@noix-dev/brix-react';
import { cn } from '../lib/cn.ts';

export interface DialogProps {
  open: boolean;
  onClose: () => void;
  title: string;
  children: ReactNode;
  size?: 'default' | 'wide';
  /** false keeps the dialog open until its owner closes it (a button that
   *  calls onClose and unmounts it), e.g. while a request it started runs or
   *  while it shows a one-time secret. Escape is cancelled; a close the
   *  browser forces anyway (Chrome's close watcher lets a repeated Escape
   *  through) is undone by opening the dialog again, and onClose is not
   *  called. Route changes are the owner's to block (lib/holdPage.ts). */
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
 * Brix overlays opened inside it (a select list, a tooltip) are drawn
 * inside the <dialog>: everything outside a modal dialog is inert.
 */
export function Dialog({ open, onClose, title, children, size = 'default', dismissible = true }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const [element, setElement] = useState<HTMLDialogElement | null>(null);
  const titleId = useId();

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (open && !el.open) el.showModal();
    if (!open && el.open) el.close();
  }, [open]);

  return (
    <dialog
      ref={(el) => {
        ref.current = el;
        setElement(el);
      }}
      aria-labelledby={titleId}
      // Only this dialog's own events: React bubbles them from nested dialogs.
      onClose={(e) => {
        if (e.target !== e.currentTarget) return;
        if (open && !dismissible) {
          e.currentTarget.showModal();
          return;
        }
        onClose();
      }}
      onCancel={(e) => {
        if (e.target === e.currentTarget && !dismissible) e.preventDefault();
      }}
      // m-auto: Tailwind's preflight resets the margin a native dialog
      // centres itself with.
      className={cn(SIZE[size], 'm-auto max-w-[92vw] rounded-lg border border-border bg-card p-0 text-foreground backdrop:bg-black/60')}
    >
      {open && (
        <PortalTargetProvider target={element ?? undefined}>
          <h2 id={titleId} className="border-b border-border px-5 py-4 text-base font-semibold">
            {title}
          </h2>
          <div className="p-5">{children}</div>
        </PortalTargetProvider>
      )}
    </dialog>
  );
}
