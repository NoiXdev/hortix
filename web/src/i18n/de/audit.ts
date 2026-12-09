import type { Catalogue } from '../types.ts';

export const deAudit: Catalogue['audit'] = {
  columns: { at: 'Zeit', actor: 'Akteur', action: 'Aktion', object: 'Objekt', detail: 'Details' },
  empty: 'Noch keine Einträge.',
  loadMore: 'Mehr laden',
};
