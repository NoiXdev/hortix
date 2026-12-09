import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { useT } from '../i18n/useT.ts';
import { Button } from './button.tsx';
import { Dialog } from './dialog.tsx';
import { ConfirmContext, type ConfirmFn, type ConfirmOptions } from './confirmContext.ts';

interface Pending {
  options: ConfirmOptions;
  resolve: (answer: boolean) => void;
}

/**
 * ConfirmProvider renders the one confirmation dialog of the app; pages ask
 * through useConfirm (confirmContext.ts). A question asked while another is
 * open answers the open one with false. Focus starts on Cancel, so Enter
 * never confirms a deletion by accident.
 */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const t = useT();
  const [pending, setPending] = useState<Pending | null>(null);
  const current = useRef<Pending | null>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);

  // After the Dialog's own effect (a child's effects run first), so the
  // dialog is already modal when Cancel takes the focus.
  useEffect(() => {
    if (pending) cancelRef.current?.focus();
  }, [pending]);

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
      <Dialog open={pending !== null} onClose={() => settle(false)} title={options?.title ?? t('common.confirmTitle')}>
        {options?.message && <p className="text-sm">{options.message}</p>}
        <div className="mt-5 flex justify-end gap-2">
          <Button ref={cancelRef} onClick={() => settle(false)}>
            {t('common.cancel')}
          </Button>
          <Button variant={options?.destructive ? 'danger' : 'primary'} onClick={() => settle(true)}>
            {options?.confirmLabel ?? t('common.confirm')}
          </Button>
        </div>
      </Dialog>
    </ConfirmContext.Provider>
  );
}
