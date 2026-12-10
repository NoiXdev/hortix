import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { I18nProvider } from '../i18n/I18nProvider.tsx';
import { RestoreStateBadge, RunStatusBadge, StatusBadge } from './status.tsx';

describe('StatusBadge', () => {
  it.each([
    ['ok', '--hx-ok', 'OK'],
    ['warning', '--hx-warn', 'Warning'],
    ['failed', '--hx-fail', 'Failed'],
    ['unknown', '--hx-unknown', 'Unknown'],
  ] as const)('shows %s in %s', (health, token, label) => {
    const { container } = render(<StatusBadge health={health} />);
    const badge = screen.getByText(label).closest('[data-health]');
    expect(badge).toHaveAttribute('data-health', health);
    expect(badge?.getAttribute('style')).toContain(`var(${token})`);
    // The other status tokens and gold never appear.
    for (const other of ['--hx-ok', '--hx-warn', '--hx-fail', '--hx-unknown'].filter((t) => t !== token)) {
      expect(container.innerHTML).not.toContain(other);
    }
    expect(container.innerHTML).not.toMatch(/accent|#ffb020/i);
  });
});

describe('RunStatusBadge', () => {
  it.each([
    ['ok', 'ok', 'OK'],
    ['partial', 'warning', 'Partial'],
    ['failed', 'failed', 'Failed'],
    ['skipped_busy', 'warning', 'Skipped (busy)'],
    ['running', 'unknown', 'Running'],
    ['missed', 'failed', 'Missed'],
  ] as const)('shows a %s run in the %s colour', (status, health, label) => {
    render(<RunStatusBadge status={status} />);
    expect(screen.getByText(label).closest('[data-health]')).toHaveAttribute('data-health', health);
  });

  it('shows a missed run in the failed colour, in English and German', () => {
    const { unmount } = render(<RunStatusBadge status="missed" />);
    const en = screen.getByText('Missed').closest('[data-health]');
    expect(en?.getAttribute('style')).toContain('var(--hx-fail)');
    unmount();
    render(
      <I18nProvider lang="de">
        <RunStatusBadge status="missed" />
      </I18nProvider>,
    );
    expect(screen.getByText('Ausgeblieben').closest('[data-health]')).toHaveAttribute('data-health', 'failed');
  });

  it('takes a label for a run status with more to say', () => {
    render(<RunStatusBadge status="missed" label="Missed: expected at 03:00" />);
    expect(screen.getByText('Missed: expected at 03:00').closest('[data-health]')).toHaveAttribute('data-health', 'failed');
  });
});

describe('RestoreStateBadge', () => {
  it.each([
    ['planning', 'warning', 'Planning'],
    ['planned', 'unknown', 'Planned'],
    ['plan_failed', 'failed', 'Planning failed'],
    ['running', 'warning', 'Running'],
    ['finished', 'ok', 'Finished'],
    ['failed', 'failed', 'Failed'],
    ['interrupted', 'failed', 'Interrupted'],
  ] as const)('shows a %s restore in the %s colour', (state, health, label) => {
    render(<RestoreStateBadge state={state} />);
    expect(screen.getByText(label).closest('[data-health]')).toHaveAttribute('data-health', health);
  });
});
