import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ToastProvider } from './toast.tsx';
import { useToast } from './toastContext.ts';
import { ApiError } from '../api/problem.ts';

function Trigger() {
  const toast = useToast();
  return (
    <>
      <button type="button" onClick={() => toast.success('Backup requested')}>
        ok
      </button>
      <button type="button" onClick={() => toast.error(new ApiError(409, { detail: 'agent offline' }))}>
        fail
      </button>
      <button type="button" onClick={() => toast.error(new ApiError(409, { detail: 'in use', refs: ['daily', 'weekly'] }))}>
        in use
      </button>
    </>
  );
}

function renderIt() {
  render(
    <ToastProvider>
      <Trigger />
    </ToastProvider>,
  );
  return userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
}

beforeEach(() => {
  // shouldAdvanceTime: the clock also runs on its own, so user-event and
  // React's scheduling do not stall.
  vi.useFakeTimers({ shouldAdvanceTime: true });
});

afterEach(() => {
  vi.useRealTimers();
});

describe('toast', () => {
  it('shows a success that goes away by itself', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'ok' }));
    expect(screen.getByRole('status')).toHaveTextContent('Backup requested');
    act(() => vi.advanceTimersByTime(10_000));
    expect(screen.queryByText('Backup requested')).not.toBeInTheDocument();
  });

  it('keeps an error, announced as an alert, until it is closed', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'fail' }));
    expect(screen.getByRole('alert')).toHaveTextContent('agent offline');
    act(() => vi.advanceTimersByTime(10 * 60_000));
    expect(screen.getByRole('alert')).toHaveTextContent('agent offline');
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('names what still uses an item', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'in use' }));
    expect(screen.getByRole('alert')).toHaveTextContent('in use Still used by: daily, weekly');
  });
});
