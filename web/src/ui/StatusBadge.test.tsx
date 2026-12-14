import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { RestoreStateBadge, RunStatusBadge, StatusBadge } from './status.tsx';

const tone = (label: string) => screen.getByText(label).closest('[data-slot="badge"]')?.getAttribute('data-tone');

describe('StatusBadge', () => {
  it.each([
    ['ok', 'success', 'OK'],
    ['warning', 'warning', 'Warning'],
    ['failed', 'danger', 'Failed'],
    ['unknown', 'neutral', 'Unknown'],
  ] as const)('renders health %s with the %s tone and never the brand tone', (health, expected, label) => {
    const { container } = render(<StatusBadge health={health} />);
    expect(tone(label)).toBe(expected);
    // Gold (the brand) is never a status colour.
    expect(container.innerHTML).not.toMatch(/brand|accent|primary|#ffb020/i);
  });

  it('takes a label that replaces the health word', () => {
    render(<StatusBadge health="warning" label="Retrying" />);
    expect(tone('Retrying')).toBe('warning');
  });
});

describe('RunStatusBadge', () => {
  it.each([
    ['ok', 'success', 'OK'],
    ['partial', 'warning', 'Partial'],
    ['failed', 'danger', 'Failed'],
    ['skipped_busy', 'warning', 'Skipped (busy)'],
    ['running', 'neutral', 'Running'],
    ['missed', 'danger', 'Missed'],
  ] as const)('shows a %s run with the %s tone', (status, expected, label) => {
    render(<RunStatusBadge status={status} />);
    expect(tone(label)).toBe(expected);
  });

  it('shows a missed run with the danger tone, in English and German', () => {
    const { unmount } = render(<RunStatusBadge status="missed" />);
    expect(tone('Missed')).toBe('danger');
    unmount();
    render(
      <I18nProvider lang="de">
        <RunStatusBadge status="missed" />
      </I18nProvider>,
    );
    expect(tone('Ausgeblieben')).toBe('danger');
  });

  it('takes a label for a run status with more to say', () => {
    render(<RunStatusBadge status="missed" label="Missed: expected at 03:00" />);
    expect(tone('Missed: expected at 03:00')).toBe('danger');
  });
});

describe('RestoreStateBadge', () => {
  it.each([
    ['planning', 'warning', 'Planning'],
    ['planned', 'neutral', 'Planned'],
    ['plan_failed', 'danger', 'Planning failed'],
    ['running', 'warning', 'Running'],
    ['finished', 'success', 'Finished'],
    ['failed', 'danger', 'Failed'],
    ['interrupted', 'danger', 'Interrupted'],
  ] as const)('shows a %s restore with the %s tone', (state, expected, label) => {
    render(<RestoreStateBadge state={state} />);
    expect(tone(label)).toBe(expected);
  });
});
