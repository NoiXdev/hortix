import type { Catalogue } from '../types.ts';

export const deShell: Catalogue['shell'] = {
  nav: {
    label: 'Hauptnavigation',
    groups: { backups: 'Backups', admin: 'Verwaltung', personal: 'Persönlich' },
    overview: 'Übersicht',
    agents: 'Agenten',
    targets: 'Ziele',
    policies: 'Richtlinien',
    credentials: 'Zugangsdaten',
    notifications: 'Benachrichtigungen',
    users: 'Benutzer',
    audit: 'Audit',
    encryption: 'Verschlüsselung',
    account: 'Konto',
  },
  language: 'Sprache',
  logout: 'Abmelden',
  version: 'v{version}',
  roles: { admin: 'Admin', viewer: 'Betrachter' },
};
