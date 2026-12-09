import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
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
    </>
  );
}

describe('toast', () => {
  it('shows a success and a problem detail', async () => {
    render(
      <ToastProvider>
        <Trigger />
      </ToastProvider>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'ok' }));
    expect(await screen.findByText('Backup requested')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'fail' }));
    expect(await screen.findByText('agent offline')).toBeInTheDocument();
  });
});
