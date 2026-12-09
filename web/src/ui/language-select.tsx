import { useLang, useT } from '../i18n/useT.ts';
import { LANG_NAMES, LANGS, isLang } from '../i18n/types.ts';

/** LanguageSelect switches the UI language and stores the choice. */
export function LanguageSelect() {
  const t = useT();
  const { lang, setLang } = useLang();
  return (
    <select
      aria-label={t('shell.language')}
      value={lang}
      onChange={(e) => {
        if (isLang(e.target.value)) setLang(e.target.value);
      }}
      className="h-8 rounded-md border border-border bg-ink px-2 text-sm text-text"
    >
      {LANGS.map((l) => (
        <option key={l} value={l}>
          {LANG_NAMES[l]}
        </option>
      ))}
    </select>
  );
}
