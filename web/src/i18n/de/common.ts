import type { Catalogue } from '../types.ts';

export const deCommon: Catalogue['common'] = {
  product: 'Hortix',
  loading: 'Wird geladen …',
  save: 'Speichern',
  cancel: 'Abbrechen',
  confirm: 'Bestätigen',
  confirmTitle: 'Sind Sie sicher?',
  close: 'Schließen',
  required: 'Pflichtfeld.',
  edit: 'Bearbeiten',
  delete: 'Löschen',
  duplicate: 'Duplizieren',
  newName: 'Neuer Name',
  actions: 'Aktionen',
  secretSet: 'Ein Wert ist gesetzt. Feld leer lassen, um ihn zu behalten.',
  managed: { badge: 'Per Konfiguration verwaltet', removed: 'Aus der Konfiguration entfernt, wird noch verwendet' },
  items: { one: '{count} Eintrag', other: '{count} Einträge' },
  errors: {
    network: 'Der Hub ist nicht erreichbar.',
    unexpected: 'Etwas ist schiefgegangen.',
    usedBy: 'Noch verwendet von:',
    pageFailed: 'Diese Seite konnte nicht geladen werden.',
    retry: 'Erneut versuchen',
    notFound: 'Diese Seite gibt es nicht.',
    toOverview: 'Zur Übersicht',
  },
};
