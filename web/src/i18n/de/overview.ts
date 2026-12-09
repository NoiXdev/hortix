import type { Catalogue } from '../types.ts';

export const deOverview: Catalogue['overview'] = {
  tiles: {
    agents: 'Hosts online',
    offline: 'Hosts offline',
    allOnline: 'Alle Hosts sind online.',
    jobs: 'Jobs nach Zustand',
    sizes: 'Größe der letzten Backups',
    noTargets: 'Keine Ziele konfiguriert.',
    targetsUnavailable: 'Ziele sind nicht verfügbar.',
  },
  jobsTitle: 'Jobs',
  empty: {
    title: 'Noch keine Hosts',
    body: 'Registrieren Sie einen Host, dann erscheinen seine beschrifteten Container hier als Backup-Jobs.',
    cta: 'Ersten Host hinzufügen',
  },
};
