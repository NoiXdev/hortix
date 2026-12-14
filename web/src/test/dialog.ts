import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

/**
 * pressOutside presses the scrim of the open Brix dialog, as a click beside
 * the panel does: a dismissible dialog closes, a persistent one stays.
 */
export async function pressOutside() {
  const scrims = screen.getAllByTestId('dialog-overlay');
  await userEvent.click(scrims[scrims.length - 1]);
}

/**
 * confirmDelete types `name` into the typed confirmation of a DeleteDialog
 * and presses its Delete button.
 */
export async function confirmDelete(dialog: HTMLElement, name: string) {
  await userEvent.type(within(dialog).getByLabelText(`Type ${name} to confirm`), name);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
}
