import type { Catalogue } from '../types.ts';

export const deSystem: Catalogue['system'] = {
  reload: {
    button: 'Konfiguration neu laden',
    done: 'Konfiguration neu geladen.',
    warningsTitle: 'Konfiguration mit Warnungen neu geladen',
    warningsIntro: 'Der Hub verwendet die neue Konfiguration. Prüfen Sie diese Warnungen:',
    failedTitle: 'Neuladen der Konfiguration fehlgeschlagen',
    failedIntro: 'Der Hub behält seine aktuelle Konfiguration. Korrigieren Sie diese Zeilen in der Konfigurationsdatei:',
  },
};
