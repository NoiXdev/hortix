import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { AlertTriangle, CheckCircle2, X } from 'lucide-react';
import { isApiError } from '../api/problem.ts';
import { useT } from '../i18n/useT.ts';
import { errorText } from './errorText.ts';
import { ToastContext, type ToastApi } from './toastContext.ts';

interface Toast {
  id: number;
  text: string;
  tone: 'success' | 'error';
}

const SUCCESS_MS = 5000;

/**
 * ToastProvider shows short notices at the bottom right; pages raise them
 * with useToast (toastContext.ts). A success is a polite status that goes
 * away by itself; an error is an alert that stays until it is closed, so
 * nobody misses why something did not happen.
 */
export function ToastProvider({ children }: { children: ReactNode }) {
  const t = useT();
  const [toasts, setToasts] = useState<Toast[]>([]);
  const nextId = useRef(1);
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());

  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  const dismiss = useCallback((id: number) => setToasts((prev) => prev.filter((m) => m.id !== id)), []);

  const push = useCallback(
    (text: string, tone: Toast['tone']) => {
      const id = nextId.current++;
      setToasts((prev) => [...prev, { id, text, tone }]);
      if (tone === 'error') return;
      const timer = setTimeout(() => {
        timers.current.delete(timer);
        dismiss(id);
      }, SUCCESS_MS);
      timers.current.add(timer);
    },
    [dismiss],
  );

  const api = useMemo<ToastApi>(
    () => ({
      success: (text) => push(text, 'success'),
      error: (err) => {
        if (typeof err === 'string') return push(err, 'error');
        const refs = isApiError(err) ? err.refs : [];
        const text = errorText(err, t);
        push(refs.length > 0 ? `${text} ${t('common.errors.usedBy')} ${refs.join(', ')}` : text, 'error');
      },
    }),
    [push, t],
  );

  return (
    <ToastContext.Provider value={api}>
      {children}
      <div className="fixed right-4 bottom-4 z-50 flex flex-col gap-2">
        {toasts
          .filter((m) => m.tone === 'error')
          .map((m) => (
            <div key={m.id} role="alert" className="flex items-start gap-2 rounded-md border border-destructive/40 bg-card px-4 py-2.5 text-sm text-foreground shadow-lg">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />
              <span className="max-w-md">{m.text}</span>
              <button type="button" aria-label={t('common.close')} onClick={() => dismiss(m.id)} className="ml-2 text-muted-foreground hover:text-foreground">
                <X className="h-4 w-4" aria-hidden="true" />
              </button>
            </div>
          ))}
        {/* Always present, so a screen reader announces what appears in it. */}
        <div role="status" aria-live="polite" className="flex flex-col gap-2">
          {toasts
            .filter((m) => m.tone === 'success')
            .map((m) => (
              <div key={m.id} className="flex items-center gap-2 rounded-md border border-border bg-card px-4 py-2.5 text-sm text-foreground shadow-lg">
                <CheckCircle2 className="h-4 w-4 text-success" aria-hidden="true" />
                {m.text}
              </div>
            ))}
        </div>
      </div>
    </ToastContext.Provider>
  );
}
