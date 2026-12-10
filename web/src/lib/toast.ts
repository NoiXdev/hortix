import { useMemo } from 'react';
import { toast } from '@noix-dev/brix-core';
import { isApiError } from '../api/problem.ts';
import { useT } from '../i18n/useT.ts';
import { errorText } from '../ui/errorText.ts';

export interface ToastApi {
  /** A mutation went through: "Backup requested". Goes away by itself. */
  success: (text: string) => void;
  /**
   * A request failed: an ApiError shows its problem detail, a network
   * failure "the hub cannot be reached"; a string is shown as is. Stays
   * until closed. The refs of an in-use 409 are listed as text; show such
   * a 409 inline with ErrorBanner instead, where they become links
   * (api/refs.ts).
   */
  error: (err: unknown) => void;
}

/**
 * useToast returns the app's toasts, drawn by the one Brix ToastHost that
 * App mounts. A success is a polite status that goes away by itself; an
 * error is an alert that stays until it is closed, so nobody misses why
 * something did not happen.
 */
export function useToast(): ToastApi {
  const t = useT();
  return useMemo<ToastApi>(
    () => ({
      success: (text) => toast.success(text),
      error: (err) => {
        // The empty message keeps Brix's generic fallback line off: our text is the whole message.
        if (typeof err === 'string') return toast.error(err, '');
        const refs = isApiError(err) ? err.refs : [];
        const text = errorText(err, t);
        toast.error(refs.length > 0 ? `${text} ${t('common.errors.usedBy')} ${refs.join(', ')}` : text, '');
      },
    }),
    [t],
  );
}
