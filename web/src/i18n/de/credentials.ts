import type { Catalogue } from '../types.ts';

export const deCredentials: Catalogue['credentials'] = {
  new: 'Neue Zugangsdaten',
  empty: 'Noch keine Zugangsdaten.',
  columns: { id: 'ID', user: 'Benutzer', password: 'Passwort', usedBy: 'Verwendet von' },
  passwordSet: 'Gesetzt',
  passwordMissing: 'Nicht gesetzt',
  form: {
    titleNew: 'Neue Zugangsdaten',
    titleEdit: 'Zugangsdaten {id} bearbeiten',
    id: 'ID',
    idHint: 'Der Name, auf den ein hortix.db.credential-Label verweist: Kleinbuchstaben, Ziffern, _ und -.',
    idInvalid: 'Kleinbuchstaben, Ziffern, _ und -, beginnend mit Buchstabe oder Ziffer, bis zu 63 Zeichen.',
    user: 'Benutzer',
    password: 'Passwort',
    created: 'Zugangsdaten {id} angelegt.',
    updated: 'Zugangsdaten {id} gespeichert.',
  },
  delete: {
    title: 'Zugangsdaten {id} löschen?',
    message: 'Jobs, deren Label diese Zugangsdaten nennt, können ihre Datenbank nicht mehr sichern.',
    done: 'Zugangsdaten {id} gelöscht.',
  },
};
