import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { SecretField } from './secret-field.tsx';

function Harness({ multiline = false, isSet = false, error }: { multiline?: boolean; isSet?: boolean; error?: string }) {
  const [value, setValue] = useState('');
  return (
    <I18nProvider lang="en">
      <SecretField id="s" label="Token" hint="From the vault." isSet={isSet} multiline={multiline} error={error} value={value} onChange={(e) => setValue(e.currentTarget.value)} />
    </I18nProvider>
  );
}

describe('SecretField', () => {
  it('never shows a secret until revealed and never writes it to storage', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    const input = screen.getByLabelText('Token');
    expect(input).toHaveValue('');
    await user.type(input, 'top-secret-1');
    expect(input).toHaveAttribute('type', 'password');

    const reveal = screen.getByRole('button', { name: 'Show value' });
    expect(reveal).toHaveAttribute('aria-pressed', 'false');
    await user.click(reveal);
    expect(input).toHaveAttribute('type', 'text');
    expect(reveal).toHaveAttribute('aria-pressed', 'true');
    await user.click(reveal);
    expect(input).toHaveAttribute('type', 'password');

    expect(JSON.stringify({ ...localStorage })).not.toContain('top-secret-1');
    expect(JSON.stringify({ ...sessionStorage })).not.toContain('top-secret-1');
  });

  it('is a Brix form field with its hint, the stored note and the error tied to the input', () => {
    render(<Harness isSet error="Too short." />);
    const input = screen.getByLabelText('Token');
    expect(input).toHaveAttribute('data-slot', 'input');
    expect(input.closest('[data-slot="form-field"]')).not.toBeNull();
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveAccessibleDescription(/From the vault\. A value is set\. Leave the field empty to keep it\..*Too short\./);
    expect(screen.getByRole('alert')).toHaveTextContent('Too short.');
  });

  it('masks a multi-line secret until revealed', async () => {
    const user = userEvent.setup();
    render(<Harness multiline />);
    const area = screen.getByLabelText('Token');
    expect(area.tagName).toBe('TEXTAREA');
    expect(area).toHaveAttribute('data-slot', 'textarea');
    expect(area).toHaveClass('[-webkit-text-security:disc]');
    await user.click(screen.getByRole('button', { name: 'Show value' }));
    expect(area).not.toHaveClass('[-webkit-text-security:disc]');
  });
});
