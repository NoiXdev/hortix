import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { ConfirmProvider, useConfirm } from './confirm.tsx';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { BrixLabels } from '../i18n/BrixLabels.tsx';

function Asker({ onConfirmed = () => {} }: { onConfirmed?: () => void }) {
  const confirm = useConfirm();
  const [answer, setAnswer] = useState('none');
  return (
    <>
      <button
        type="button"
        onClick={async () => {
          const ok = await confirm({ title: 'Revoke host web-1?', message: 'It can no longer send backups.', confirmLabel: 'Revoke', destructive: true });
          if (ok) onConfirmed();
          setAnswer(String(ok));
        }}
      >
        ask
      </button>
      <span>answer: {answer}</span>
    </>
  );
}

function renderIt(onConfirmed?: () => void) {
  render(
    <I18nProvider lang="en">
      <BrixLabels>
        <ConfirmProvider>
          <Asker onConfirmed={onConfirmed} />
        </ConfirmProvider>
      </BrixLabels>
    </I18nProvider>,
  );
}

describe('confirm', () => {
  it('resolves true on confirm', async () => {
    const onConfirmed = vi.fn();
    renderIt(onConfirmed);
    await userEvent.click(screen.getByRole('button', { name: 'ask' }));
    expect(screen.getByRole('alertdialog', { name: 'Revoke host web-1?' })).toHaveTextContent('It can no longer send backups.');
    await userEvent.click(screen.getByRole('button', { name: 'Revoke' }));
    expect(await screen.findByText('answer: true')).toBeInTheDocument();
    expect(onConfirmed).toHaveBeenCalledTimes(1);
  });

  it('resolves false on cancel', async () => {
    renderIt();
    await userEvent.click(screen.getByRole('button', { name: 'ask' }));
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByText('answer: false')).toBeInTheDocument();
  });

  it('resolves false on Escape and returns focus to the trigger', async () => {
    const onConfirmed = vi.fn();
    renderIt(onConfirmed);
    const trigger = screen.getByRole('button', { name: 'ask' });
    await userEvent.click(trigger);
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();
    await userEvent.keyboard('{Escape}');
    expect(await screen.findByText('answer: false')).toBeInTheDocument();
    expect(onConfirmed).not.toHaveBeenCalled();
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it('resolves false on a click outside the dialog and runs nothing', async () => {
    const onConfirmed = vi.fn();
    renderIt(onConfirmed);
    await userEvent.click(screen.getByRole('button', { name: 'ask' }));
    // Brix dismisses on a press outside the panel: the scrim.
    await userEvent.click(screen.getByTestId('dialog-overlay'));
    expect(await screen.findByText('answer: false')).toBeInTheDocument();
    expect(onConfirmed).not.toHaveBeenCalled();
  });
});
