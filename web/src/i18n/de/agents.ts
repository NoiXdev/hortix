import type { Catalogue } from '../types.ts';

export const deAgents: Catalogue['agents'] = {
  back: 'Übersicht',
  rename: 'Umbenennen',
  nameLabel: 'Name',
  revoke: 'Widerrufen',
  revokeTitle: 'Host {name} widerrufen?',
  revokeMessage: 'Der Host wird vom Hub getrennt und kann keine Backups mehr erstellen. Das lässt sich nicht rückgängig machen.',
  revoked: 'Host {name} widerrufen.',
  renamed: 'Host umbenannt.',
  details: {
    id: 'ID',
    version: 'Version',
    state: 'Status',
    lastSeen: 'Zuletzt gesehen',
    timezone: 'Zeitzone',
    enrolled: 'Registriert',
    never: 'nie',
    unknown: 'unbekannt',
  },
  state: { online: 'Online', offline: 'Offline', revoked: 'Widerrufen' },
  orphans: {
    title: 'Label-Probleme',
    hint: 'Container auf diesem Host, deren Labels zu keinem Job gehören.',
    container: 'Container',
    label: 'Label',
    message: 'Problem',
  },
  jobsTitle: 'Jobs',
};
