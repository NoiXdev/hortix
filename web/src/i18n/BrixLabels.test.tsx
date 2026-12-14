import { Pagination } from '@noix-dev/brix-react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { LanguageSelect } from '../ui/language-select.tsx';
import { BrixLabels } from './BrixLabels.tsx';
import { I18nProvider } from './I18nProvider.tsx';

describe('BrixLabels', () => {
  it("gives Brix's own words the UI language, and follows a switch at run time", async () => {
    render(
      <I18nProvider lang="de">
        <BrixLabels>
          <LanguageSelect />
          <Pagination currentPage={1} lastPage={3} total={30} perPage={10} />
        </BrixLabels>
      </I18nProvider>,
    );
    expect(screen.getByRole('button', { name: 'Nächste Seite' })).toBeInTheDocument();

    await userEvent.click(screen.getByRole('combobox', { name: 'Sprache' }));
    await userEvent.click(screen.getByRole('option', { name: 'English' }));

    expect(screen.getByRole('button', { name: 'Next page' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Nächste Seite' })).not.toBeInTheDocument();
  });
});
