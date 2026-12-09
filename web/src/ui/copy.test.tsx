import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { CopyBlock } from './copy.tsx';

describe('CopyBlock', () => {
  it('selects the value for a manual copy where there is no Clipboard API (plain HTTP)', async () => {
    const user = userEvent.setup();
    const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    try {
      render(
        <I18nProvider lang="en">
          <CopyBlock label="Token" value="abc.def" wrap />
        </I18nProvider>,
      );
      await user.click(screen.getByRole('button', { name: 'Copy Token' }));
      expect(screen.getByRole('status')).toHaveTextContent(/The text is selected/);
      expect(window.getSelection()?.toString()).toBe('abc.def');
    } finally {
      if (original) Object.defineProperty(navigator, 'clipboard', original);
      else Reflect.deleteProperty(navigator, 'clipboard');
    }
  });
});
