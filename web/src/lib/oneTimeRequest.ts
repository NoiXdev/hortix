import { useCallback, useEffect, useRef, useState } from 'react';

export type OneTimeState<T> =
  | { status: 'idle' }
  | { status: 'pending' }
  | { status: 'success'; data: T }
  | { status: 'error'; error: unknown };

export interface OneTimeRequest<A, T> {
  /** Sends the request; ignored while one runs (no double submit). */
  run: (args: A) => void;
  /** The answer, while the calling component is mounted. */
  data: T | undefined;
  error: unknown;
  busy: boolean;
  /** busy, or holding an answer: the dialog must not be closed or the page
   *  left except by its own close button (Dialog persistent and hideClose,
   *  useHoldPage). */
  holding: boolean;
}

/**
 * useOneTimeRequest sends a request whose answer is a one-time secret (an
 * enrollment token, the hub private key, a TOTP secret) and keeps the
 * answer in the calling component's state only: not in the query cache and
 * not in the mutation cache (useMutation would keep `data` there until its
 * gc runs). Render the caller inside a Dialog, whose content unmounts on
 * close: the value is gone with it, and reopening starts empty.
 *
 * The request is never retried. While `holding`, the caller keeps its
 * dialog open (`persistent={holding} hideClose={holding}`) and the page
 * (`useHoldPage`), so the answer cannot be lost to Escape, a press outside
 * or a route change. An answer that
 * arrives after the component unmounted anyway is dropped, not stored.
 */
export function useOneTimeRequest<A, T>(request: (args: A) => Promise<T>): OneTimeRequest<A, T> {
  const [state, setState] = useState<OneTimeState<T>>({ status: 'idle' });
  const mounted = useRef(false);
  const running = useRef(false);
  const latest = useRef(request);

  useEffect(() => {
    latest.current = request;
  });
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const run = useCallback((args: A) => {
    if (running.current) return;
    running.current = true;
    setState({ status: 'pending' });
    latest
      .current(args)
      .then(
        (data): OneTimeState<T> => ({ status: 'success', data }),
        (error: unknown): OneTimeState<T> => ({ status: 'error', error }),
      )
      .then((next) => {
        running.current = false;
        if (mounted.current) setState(next);
      });
  }, []);

  return {
    run,
    data: state.status === 'success' ? state.data : undefined,
    error: state.status === 'error' ? state.error : null,
    busy: state.status === 'pending',
    holding: state.status === 'pending' || state.status === 'success',
  };
}
