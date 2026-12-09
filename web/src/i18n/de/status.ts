import type { Catalogue } from '../types.ts';

export const deStatus: Catalogue['status'] = {
  ok: 'OK',
  warning: 'Warnung',
  failed: 'Fehlgeschlagen',
  unknown: 'Unbekannt',
};
