import type { Catalogue } from '../types.ts';

export const deShell: Catalogue['shell'] = {
  nav: {
    label: 'Hauptnavigation',
    overview: 'Übersicht',
    agents: 'Agenten',
    targets: 'Ziele',
    policies: 'Richtlinien',
    credentials: 'Zugangsdaten',
    users: 'Benutzer',
    audit: 'Audit',
    encryption: 'Verschlüsselung',
    account: 'Konto',
  },
  language: 'Sprache',
  userMenu: 'Benutzermenü',
  logout: 'Abmelden',
  version: 'v{version}',
  roles: { admin: 'Admin', viewer: 'Betrachter' },
  placeholder: 'Diese Seite ist noch nicht fertig.',
};
