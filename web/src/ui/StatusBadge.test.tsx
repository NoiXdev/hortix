import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { StatusBadge } from './status.tsx';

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
