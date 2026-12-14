import { within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

/**
 * chooseOption picks `option` in the Brix select named `label`: it opens
 * the trigger (a combobox) and presses the option. A select in a dialog
 * draws its list inside the dialog, so pass the dialog as `scope`.
 */
export async function chooseOption(label: string | RegExp, option: string | RegExp, scope: HTMLElement = document.body) {
  await userEvent.click(within(scope).getByRole('combobox', { name: label }));
  await userEvent.click(await within(scope).findByRole('option', { name: option }));
}

