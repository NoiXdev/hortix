import type { Catalogue } from '../types.ts';

export const deCredentials: Catalogue['credentials'] = {
  new: 'Neue Zugangsdaten',
  empty: 'Noch keine Zugangsdaten.',
  columns: { id: 'ID', user: 'Benutzer', password: 'Passwort', jobs: 'Jobs' },
  passwordSet: 'Gesetzt',
  passwordMissing: 'Nicht gesetzt',
  uses: {
    waiting: 'Wartet auf Freigabe',
    allowed: 'Freigegeben',
    gone: 'Freigegeben, Job fehlt',
    allow: 'Freigeben',
    remove: 'Entziehen',
    done: 'Zugangsdaten {id} für {job} freigegeben.',
    removed: 'Freigabe von {id} für {job} entzogen.',
  },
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
