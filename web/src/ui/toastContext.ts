import { createContext, useContext } from 'react';

export interface ToastApi {
  /** A mutation went through: "Backup requested". */
  success: (text: string) => void;
  /** A request failed: an ApiError shows its problem detail, a network
   *  failure "the hub cannot be reached"; a string is shown as is. */
  error: (err: unknown) => void;
}

export const ToastContext = createContext<ToastApi | null>(null);

/** useToast returns the toasts of the ToastProvider. */
export function useToast(): ToastApi {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error('useToast must be used within a ToastProvider');
  return ctx;
}
