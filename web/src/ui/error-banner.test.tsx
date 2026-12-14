import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router';
import type { ReactNode } from 'react';
import { ErrorBanner } from './error-banner.tsx';
import { ApiError } from '../api/problem.ts';

describe('ErrorBanner', () => {
  it('renders nothing without an error', () => {
    const { container } = render(<ErrorBanner error={null} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('shows the problem detail', () => {
    render(<ErrorBanner error={new ApiError(502, { detail: 'hub unreachable' })} />);
    expect(screen.getByRole('alert')).toHaveTextContent('hub unreachable');
  });

  it('explains a network failure', () => {
    render(<ErrorBanner error={new TypeError('Failed to fetch')} />);
    expect(screen.getByRole('alert')).toHaveTextContent('The hub cannot be reached.');
  });

  it('lists the refs of an in-use conflict', () => {
    render(<ErrorBanner error={new ApiError(409, { detail: 'in use', refs: ['policy daily', 'job web-1/db'] })} />);
    expect(screen.getByRole('alert')).toHaveTextContent('policy daily');
    expect(screen.getByRole('alert')).toHaveTextContent('job web-1/db');
  });

  it('is a Brix danger callout announced as an alert', () => {
    render(<ErrorBanner error={new ApiError(502, { detail: 'hub unreachable' })} />);
    const alert = screen.getByRole('alert');
    expect(alert).toHaveAttribute('data-slot', 'callout');
    expect(alert).toHaveAttribute('data-tone', 'danger');
  });

  it('renders an in-use problem with links to the referencing items', async () => {
    renderInRouter(<ErrorBanner error={new ApiError(409, { detail: 'in use', refs: ['daily', 'weekly'] })} refs={{ kind: 'target' }} />);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveAttribute('data-slot', 'callout');
    expect(alert).toHaveTextContent('in use');
    expect(alert).toHaveTextContent('Still used by:');
    expect(within(alert).getByRole('link', { name: 'daily' })).toHaveAttribute('href', '/policies');
    expect(within(alert).getByRole('link', { name: 'weekly' })).toHaveAttribute('href', '/policies');
  });

  it('links the refs that have a page', async () => {
    renderInRouter(
      <ErrorBanner error={new ApiError(409, { detail: 'in use', refs: ['default', 'web-1/db'] })} refs={{ kind: 'policy', agents: [{ id: 'a-1', name: 'web-1' }] }} />,
    );
    expect(await screen.findByRole('link', { name: 'web-1/db' })).toHaveAttribute('href', '/jobs/a-1/db');
    expect(screen.queryByRole('link', { name: 'default' })).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('default');
  });
});

function renderInRouter(ui: ReactNode) {
  const root = createRootRoute({ component: () => <>{ui}</> });
  const index = createRoute({ getParentRoute: () => root, path: '/' });
  const router = createRouter({ routeTree: root.addChildren([index]), history: createMemoryHistory({ initialEntries: ['/'] }) });
  return render(<RouterProvider router={router} />);
}
