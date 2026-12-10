import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ToastHost } from '@noix-dev/brix-react';
import { useToast } from './toast.ts';
import { ApiError } from '../api/problem.ts';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { BrixLabels } from '../i18n/BrixLabels.tsx';

function Trigger() {
  const toasts = useToast();
  return (
    <>
      <button type="button" onClick={() => toasts.success('Backup requested')}>
        ok
      </button>
      <button type="button" onClick={() => toasts.error(new ApiError(409, { detail: 'agent offline' }))}>
        fail
      </button>
      <button type="button" onClick={() => toasts.error(new ApiError(409, { detail: 'target in use' }))}>
        in use plain
      </button>
      <button type="button" onClick={() => toasts.error(new ApiError(409, { detail: 'in use', refs: ['daily', 'weekly'] }))}>
        in use
      </button>
      <button type="button" onClick={() => toasts.error(new TypeError('Failed to fetch'))}>
        network
      </button>
    </>
  );
}

function renderIt() {
  render(
    <I18nProvider lang="en">
      <BrixLabels>
        <Trigger />
        <ToastHost />
      </BrixLabels>
    </I18nProvider>,
  );
  return userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
}

beforeEach(() => {
  // shouldAdvanceTime: the clock also runs on its own, so user-event and
  // React's scheduling do not stall.
  vi.useFakeTimers({ shouldAdvanceTime: true });
});

afterEach(() => {
  cleanup();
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
    expect(screen.queryByText(/Something went wrong/)).not.toBeInTheDocument();
    act(() => vi.advanceTimersByTime(10 * 60_000));
    expect(screen.getByRole('alert')).toHaveTextContent('agent offline');
    await user.click(screen.getByRole('button', { name: 'Dismiss notice' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps an API problem toast until it is closed', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'in use plain' }));
    expect(screen.getByText('target in use')).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.getByText('target in use')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Dismiss notice' }));
    expect(screen.queryByText('target in use')).not.toBeInTheDocument();
  });

  it('names what still uses an item', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'in use' }));
    expect(screen.getByRole('alert')).toHaveTextContent('in use Still used by: daily, weekly');
  });

  it('shows the hub-unreachable text for a network failure', async () => {
    const user = renderIt();
    await user.click(screen.getByRole('button', { name: 'network' }));
    expect(screen.getByText('The hub cannot be reached.')).toBeInTheDocument();
  });
});
