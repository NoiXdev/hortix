import { describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useOneTimeRequest } from './oneTimeRequest.ts';

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

describe('useOneTimeRequest', () => {
  it('keeps the answer in the component and sends once while a request runs', async () => {
    const answer = deferred<string>();
    const request = vi.fn(() => answer.promise);
    const { result } = renderHook(() => useOneTimeRequest(request));
    act(() => {
      result.current.run(undefined);
      result.current.run(undefined);
    });
    expect(result.current.busy).toBe(true);
    await act(async () => answer.resolve('secret'));
    expect(result.current.data).toBe('secret');
    expect(result.current.busy).toBe(false);
    expect(request).toHaveBeenCalledTimes(1);
  });

  it('keeps a failure as the error and does not retry', async () => {
    const request = vi.fn(() => Promise.reject(new Error('no')));
    const { result } = renderHook(() => useOneTimeRequest(request));
    await act(async () => result.current.run(undefined));
    expect(result.current.error).toEqual(new Error('no'));
    expect(result.current.data).toBeUndefined();
    expect(request).toHaveBeenCalledTimes(1);
  });

  it('drops an answer that arrives after unmount', async () => {
    const answer = deferred<string>();
    const { result, unmount } = renderHook(() => useOneTimeRequest(() => answer.promise));
    act(() => result.current.run(undefined));
    unmount();
    await act(async () => answer.resolve('secret'));
    expect(result.current.data).toBeUndefined();
  });
});
