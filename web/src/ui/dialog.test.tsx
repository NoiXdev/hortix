import { describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Dialog } from './dialog.tsx';

function renderDialog(dismissible: boolean) {
  const onClose = vi.fn();
  render(
    <Dialog open onClose={onClose} title="Secret" dismissible={dismissible}>
      <p>inside</p>
    </Dialog>,
  );
  return { onClose, dialog: screen.getByRole('dialog', { name: 'Secret' }) as HTMLDialogElement };
}

describe('Dialog', () => {
  it('closes on Escape and on a close of the browser when dismissible', async () => {
    const { onClose, dialog } = renderDialog(true);
    await userEvent.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => dialog.close());
    expect(onClose).toHaveBeenCalledTimes(1); // already closed: no second event
  });

  it('refuses Escape and undoes a forced close when not dismissible', async () => {
    const { onClose, dialog } = renderDialog(false);
    await userEvent.keyboard('{Escape}');
    expect(dialog).toHaveAttribute('open');
    // A browser may close it anyway (Chrome's close watcher on a repeated Escape).
    act(() => dialog.close());
    expect(dialog).toHaveAttribute('open');
    expect(screen.getByText('inside')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });
});
