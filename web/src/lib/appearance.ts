import { initAppearance } from '@noix-dev/brix-core';

/** The localStorage prefix of the appearance choices (`hortix.theme`, `hortix.mode`, ...). */
export const APPEARANCE_PREFIX = 'hortix';

/** The Brix themes the app ships a stylesheet for (styles/brix-theme.css). */
export const THEMES = ['hortix'] as const;

/**
 * startAppearance applies the stored theme and colour mode to the document
 * root before the first render. Nothing usable stored (garbage, another
 * app's theme name, blocked storage) means the hortix theme in dark mode;
 * the OS colour scheme is only followed when 'system' was chosen.
 */
export function startAppearance(): void {
  initAppearance(APPEARANCE_PREFIX, THEMES[0], THEMES, { defaultMode: 'dark' });
}
