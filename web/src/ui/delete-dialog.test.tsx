import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from '@tanstack/react-router';
import { ApiError } from '../api/problem.ts';
import { pressOutside } from '../test/dialog.ts';
import { DeleteDialog, type DeleteDialogProps } from './delete-dialog.tsx';

// The refs of an in-use refusal are router links, so the dialog renders in a router.
async function renderDelete(props: Partial<DeleteDialogProps> = {}) {
  const onConfirm = vi.fn();
  const onClose = vi.fn();
  const ui = <DeleteDialog title="Delete target shop?" error={null} busy={false} onConfirm={onConfirm} onClose={onClose} {...props} />;
  const root = createRootRoute({ component: () => ui });
  const index = createRoute({ getParentRoute: () => root, path: '/' });
  const router = createRouter({ routeTree: root.addChildren([index]), history: createMemoryHistory({ initialEntries: ['/'] }) });
  render(<RouterProvider router={router} />);
  return { onConfirm, onClose, dialog: await screen.findByRole('dialog', { name: 'Delete target shop?' }) };
}

describe('DeleteDialog', () => {
  it('closes on Escape without deleting', async () => {
    const { onConfirm, onClose } = await renderDelete();
    await userEvent.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it('confirms with Delete', async () => {
    const { onConfirm, dialog } = await renderDelete();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('closes on a press outside', async () => {
    const { onClose } = await renderDelete();
    await pressOutside();
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('cannot be dismissed while the delete runs', async () => {
    const { onClose, dialog } = await renderDelete({ busy: true });
    await userEvent.keyboard('{Escape}');
    await pressOutside();
    expect(onClose).not.toHaveBeenCalled();
    expect(dialog).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
  });

  it('lists what still uses the item as links on an in-use refusal', async () => {
    const error = new ApiError(409, { detail: 'target is in use', refs: ['nightly'] });
    const { dialog } = await renderDelete({ error, refs: { kind: 'target' } });
    const alert = within(dialog).getByRole('alert');
    expect(alert).toHaveTextContent('Still used by:');
    expect(within(alert).getByRole('link', { name: 'nightly' })).toHaveAttribute('href', '/policies');
  });
});
