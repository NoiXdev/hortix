import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

/**
 * chooseOption picks `option` in the Brix select named `label`: it opens
 * the trigger (a combobox, looked up in `scope`, e.g. a dialog) and presses
 * the option. The list is drawn over the page (portalled to <body>, also
 * from inside a dialog), so the option is looked up in the whole document.
 */
export async function chooseOption(label: string | RegExp, option: string | RegExp, scope: HTMLElement = document.body) {
  await userEvent.click(within(scope).getByRole('combobox', { name: label }));
  await userEvent.click(await screen.findByRole('option', { name: option }));
}
