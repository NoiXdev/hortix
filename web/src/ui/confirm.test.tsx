import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { ConfirmProvider } from './confirm.tsx';
import { useConfirm } from './confirmContext.ts';

function Asker() {
  const confirm = useConfirm();
  const [answer, setAnswer] = useState('none');
  return (
    <>
      <button
        type="button"
        onClick={async () => setAnswer(String(await confirm({ title: 'Revoke host web-1?', message: 'It can no longer send backups.', confirmLabel: 'Revoke', destructive: true })))}
      >
        ask
      </button>
      <span>answer: {answer}</span>
    </>
  );
}

describe('confirm', () => {
  it('resolves true on confirm', async () => {
    render(
      <ConfirmProvider>
        <Asker />
      </ConfirmProvider>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'ask' }));
    expect(screen.getByRole('dialog', { name: 'Revoke host web-1?' })).toHaveTextContent('It can no longer send backups.');
    await userEvent.click(screen.getByRole('button', { name: 'Revoke' }));
    expect(await screen.findByText('answer: true')).toBeInTheDocument();
  });

  it('resolves false on cancel', async () => {
    render(
      <ConfirmProvider>
        <Asker />
      </ConfirmProvider>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'ask' }));
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByText('answer: false')).toBeInTheDocument();
  });
});
