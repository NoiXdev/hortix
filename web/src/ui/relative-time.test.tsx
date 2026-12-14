import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { LanguageSelect } from './language-select.tsx';
import { useT } from '../i18n/useT.ts';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { RelativeTime } from '@noix-dev/brix-react';

const NOW = new Date('2026-12-09T12:00:00Z');
const FIVE_MIN_AGO = '2026-12-09T11:55:00Z';

// A page that words its text with useT re-renders on a switch, and takes its RelativeTime with it.
function Page() {
  const t = useT();
  return (
    <p>
      {t('common.cancel')} <RelativeTime datetime={FIVE_MIN_AGO} now={NOW} />
    </p>
  );
}

describe('RelativeTime under the UI language', () => {
  it('words the moment in the UI language, German included', () => {
    render(
      <I18nProvider lang="de">
        <RelativeTime datetime={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    expect(screen.getByText(/^vor 5 Min/)).toHaveAttribute('datetime', '2026-12-09T11:55:00.000Z');
  });

  it('words the moment in English by default', () => {
    render(
      <I18nProvider lang="en">
        <RelativeTime datetime={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    expect(screen.getByText(/5 min\. ago/)).toBeInTheDocument();
  });

  it('shows the exact time on hover', async () => {
    render(
      <I18nProvider lang="de">
        <RelativeTime datetime={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    await userEvent.hover(screen.getByText(/^vor 5 Min/));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(/2026/);
  });

  it('follows a language switch at run time', async () => {
    render(
      <I18nProvider lang="en">
        <LanguageSelect />
        <Page />
      </I18nProvider>,
    );
    expect(screen.getByText(/5 min\. ago/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('combobox'));
    await userEvent.click(screen.getByRole('option', { name: 'Deutsch' }));
    expect(await screen.findByText(/^vor 5 Min/)).toBeInTheDocument();
  });
});
