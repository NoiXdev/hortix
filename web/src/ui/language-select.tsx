import type { ComponentProps } from 'react';
import { useLang, useT } from '../i18n/useT.ts';
import { LANG_NAMES, LANGS, isLang } from '../i18n/types.ts';

/**
 * LanguageSelect switches the UI language and stores the choice (useLang).
 * Without an `id` it names itself "Language"; with one, a Field's label
 * names it (the account page).
 */
export function LanguageSelect({ id, ...aria }: Pick<ComponentProps<'select'>, 'id' | 'aria-describedby'>) {
  const t = useT();
  const { lang, setLang } = useLang();
  return (
    <select
      id={id}
      aria-label={id ? undefined : t('shell.language')}
      {...aria}
      value={lang}
      onChange={(e) => {
        if (isLang(e.target.value)) setLang(e.target.value);
      }}
      className="h-8 rounded-md border border-border bg-background px-2 text-sm text-foreground"
    >
      {LANGS.map((l) => (
        <option key={l} value={l}>
          {LANG_NAMES[l]}
        </option>
      ))}
    </select>
  );
}
