import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from 'react';
import { ConfirmDialog } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';

export interface ConfirmOptions {
  /** The question; name the object ("Revoke host web-1?"). */
  title: string;
  message?: string;
  /** Defaults to Brix's "Confirm" (in the active language). */
  confirmLabel?: string;
  /** The confirm button in the danger look (delete, revoke). */
  destructive?: boolean;
}

export type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<ConfirmFn | null>(null);

/** useConfirm returns `confirm(options)`, which resolves true on Confirm
 *  and false on Cancel, Escape or any other close. */
// The hook lives beside its provider: the one file is the whole service.
// eslint-disable-next-line react-refresh/only-export-components
export function useConfirm(): ConfirmFn {
  const ctx = useContext(ConfirmContext);
  if (!ctx) throw new Error('useConfirm must be used within a ConfirmProvider');
  return ctx;
}

interface Pending {
  options: ConfirmOptions;
  resolve: (answer: boolean) => void;
}

/**
 * ConfirmProvider renders the one Brix ConfirmDialog of the app; pages ask
 * through useConfirm. A question asked while another is open answers the
 * open one with false. Brix puts the focus on Cancel, so Enter never
 * confirms a deletion by accident, and returns it to the trigger on close.
 */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const t = useT();
  const [pending, setPending] = useState<Pending | null>(null);
  const current = useRef<Pending | null>(null);

  const settle = useCallback((answer: boolean) => {
    const p = current.current;
    current.current = null;
    setPending(null);
    p?.resolve(answer);
  }, []);

  const confirm = useCallback<ConfirmFn>(
    (options) =>
      new Promise<boolean>((resolve) => {
        current.current?.resolve(false);
        const next = { options, resolve };
        current.current = next;
        setPending(next);
      }),
    [],
  );

  const options = pending?.options;
  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <ConfirmDialog
        open={pending !== null}
        onOpenChange={(open) => {
          if (!open) settle(false);
        }}
        title={options?.title ?? t('common.confirmTitle')}
        description={options?.message}
        confirmLabel={options?.confirmLabel}
        tone={options?.destructive ? 'danger' : 'default'}
        onConfirm={() => settle(true)}
      />
    </ConfirmContext.Provider>
  );
}
