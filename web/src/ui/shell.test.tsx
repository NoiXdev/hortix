import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { json, mockApi, signedIn } from '../test/api.ts';
import { renderApp } from '../test/render.tsx';

describe('Shell', () => {
  it('lines the page header up with the content: the content container drops the head inset', async () => {
    mockApi({ ...signedIn('viewer'), 'GET /api/v1/targets': () => json({ targets: [] }) });
    renderApp('/targets');
    const heading = await screen.findByRole('heading', { name: 'Targets', level: 1 });
    // Brix's head slot: renamed in Brix, this rule would silently stop applying.
    const head = heading.closest('[data-slot="page-head"]');
    expect(head).not.toBeNull();
    const container = head?.closest('main > div');
    expect(container?.className).toContain('[&_[data-slot=page-head]]:px-0');
  });
});
