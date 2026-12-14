import type { Catalogue } from '../types.ts';

export const deJobs: Catalogue['jobs'] = {
  tableLabel: 'Jobs',
  columns: {
    health: 'Zustand',
    host: 'Host',
    job: 'Job',
    lastRun: 'Letzter Lauf',
    lastSuccess: 'Letzter Erfolg',
    nextRun: 'Nächster Lauf',
    policy: 'Richtlinie',
  },
  runStatus: {
    running: 'Läuft',
    ok: 'OK',
    partial: 'Teilweise',
    failed: 'Fehlgeschlagen',
    skipped_busy: 'Übersprungen (belegt)',
    missed: 'Ausgeblieben',
  },
  offline: 'offline',
  revoked: 'widerrufen',
  empty: 'Noch keine Jobs.',
  none: '—',
  defaultPolicy: 'Standard',
};
