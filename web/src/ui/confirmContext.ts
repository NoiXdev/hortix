import { createContext, useContext } from 'react';

export interface ConfirmOptions {
  /** The question; name the object ("Revoke host web-1?"). */
  title: string;
  message?: string;
  /** Defaults to the catalogue's "Confirm". */
  confirmLabel?: string;
  /** The confirm button in the danger look (delete, revoke). */
  destructive?: boolean;
}

export type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;

export const ConfirmContext = createContext<ConfirmFn | null>(null);

/** useConfirm returns `confirm(options)`, which resolves true on Confirm
 *  and false on Cancel, Escape or any other close. */
export function useConfirm(): ConfirmFn {
  const ctx = useContext(ConfirmContext);
  if (!ctx) throw new Error('useConfirm must be used within a ConfirmProvider');
  return ctx;
}
