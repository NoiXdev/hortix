import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { CheckCircle2, AlertTriangle } from 'lucide-react';
import { useT } from '../i18n/useT.ts';
import { cn } from '../lib/cn.ts';
import { errorText } from './errorText.ts';
import { ToastContext, type ToastApi } from './toastContext.ts';

interface Toast {
  id: number;
  text: string;
  tone: 'success' | 'error';
}

const DISMISS_MS = 5000;

/** ToastProvider shows short notices at the bottom right that go away by
 *  themselves; pages raise them with useToast (toastContext.ts). */
export function ToastProvider({ children }: { children: ReactNode }) {
  const t = useT();
  const [toasts, setToasts] = useState<Toast[]>([]);
  const nextId = useRef(1);
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());

  useEffect(() => {
    const pending = timers.current;
    return () => pending.forEach(clearTimeout);
  }, []);

  const push = useCallback((text: string, tone: Toast['tone']) => {
    const id = nextId.current++;
    setToasts((prev) => [...prev, { id, text, tone }]);
    const timer = setTimeout(() => {
      timers.current.delete(timer);
      setToasts((prev) => prev.filter((m) => m.id !== id));
    }, DISMISS_MS);
    timers.current.add(timer);
  }, []);

  const api = useMemo<ToastApi>(
    () => ({
      success: (text) => push(text, 'success'),
      error: (err) => push(typeof err === 'string' ? err : errorText(err, t), 'error'),
    }),
    [push, t],
  );

  return (
    <ToastContext.Provider value={api}>
      {children}
      <div role="status" aria-live="polite" className="fixed right-4 bottom-4 z-50 flex flex-col gap-2">
        {toasts.map((m) => (
          <div
            key={m.id}
            data-tone={m.tone}
            className={cn(
              'flex items-center gap-2 rounded-md border bg-surface px-4 py-2.5 text-sm shadow-lg',
              m.tone === 'error' ? 'border-fail/40 text-text' : 'border-border text-text',
            )}
          >
            {m.tone === 'error' ? (
              <AlertTriangle className="h-4 w-4 text-fail" aria-hidden="true" />
            ) : (
              <CheckCircle2 className="h-4 w-4 text-ok" aria-hidden="true" />
            )}
            {m.text}
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}
