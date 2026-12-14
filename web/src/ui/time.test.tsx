import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { Time } from './time.tsx';

const NOW = new Date('2026-12-09T12:00:00Z');
const FIVE_MIN_AGO = '2026-12-09T11:55:00Z';

describe('Time', () => {
  it('words the moment in the UI language, German included', () => {
    render(
      <I18nProvider lang="de">
        <Time date={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    expect(screen.getByText(/^vor 5 Min/)).toHaveAttribute('datetime', '2026-12-09T11:55:00.000Z');
  });

  it('words the moment in English by default', () => {
    render(
      <I18nProvider lang="en">
        <Time date={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    expect(screen.getByText(/5 min\. ago/)).toBeInTheDocument();
  });

  it('shows the exact time on hover', async () => {
    render(
      <I18nProvider lang="de">
        <Time date={FIVE_MIN_AGO} now={NOW} />
      </I18nProvider>,
    );
    await userEvent.hover(screen.getByText(/^vor 5 Min/));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(/2026/);
  });
});
