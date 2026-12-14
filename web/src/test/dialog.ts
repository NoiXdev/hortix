import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

/**
 * pressOutside presses the scrim of the open Brix dialog, as a click beside
 * the panel does: a dismissible dialog closes, a persistent one stays.
 */
export async function pressOutside() {
  const scrims = screen.getAllByTestId('dialog-overlay');
  await userEvent.click(scrims[scrims.length - 1]);
}

