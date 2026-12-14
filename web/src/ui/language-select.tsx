import { SelectField } from '@noix-dev/brix-react';
import { useLang, useT } from '../i18n/useT.ts';
import { LANG_NAMES, LANGS, isLang } from '../i18n/types.ts';

const OPTIONS = LANGS.map((l) => ({ value: l, label: LANG_NAMES[l] }));

/**
 * LanguageSelect switches the UI language and stores the choice (useLang),
 * as a Brix select (Brix's appearance picker has no language). Without an
 * `id` it names itself "Language"; with one, a Field's label names it (the
 * account page).
 */
export function LanguageSelect({ id, className, ...aria }: { id?: string; className?: string; 'aria-describedby'?: string }) {
  const t = useT();
  const { lang, setLang } = useLang();
  return (
    <SelectField
      id={id}
      aria-label={id ? undefined : t('shell.language')}
      {...aria}
      className={className}
      value={lang}
      onValueChange={(value) => {
        if (isLang(value)) setLang(value);
      }}
      options={OPTIONS}
    />
  );
}
