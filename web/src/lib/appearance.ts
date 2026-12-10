import { initAppearance, type ThemePreference } from '@noix-dev/brix-core';

/** The localStorage prefix of the appearance choices (`hortix.theme`, `hortix.mode`, ...). */
export const APPEARANCE_PREFIX = 'hortix';

/** The Brix themes the app ships a stylesheet for (styles/brix-theme.css). */
export const THEMES = ['hortix'] as const;

const MODE_KEY = `${APPEARANCE_PREFIX}.mode`;
const MODES: readonly string[] = ['light', 'dark', 'system'] satisfies ThemePreference[];

/**
 * startAppearance applies the stored theme and colour mode to the document
 * root before the first render. Nothing usable stored (garbage, another
 * app's theme name, blocked storage) means the hortix theme in dark mode;
 * the OS colour scheme is only followed when 'system' was chosen.
 *
 * Brix 1.1.0's initAppearance has no default mode and reads an unusable
 * mode as light, so the dark default is applied here. Like Brix's own init,
 * it reads and does not write: nothing is stored until the user chooses.
 */
export function startAppearance(): void {
  initAppearance(APPEARANCE_PREFIX, THEMES[0], THEMES);
  if (!MODES.includes(storedMode() ?? '')) document.documentElement.classList.add('dark');
}

function storedMode(): string | null {
  try {
    return localStorage.getItem(MODE_KEY);
  } catch {
    return null;
  }
}
