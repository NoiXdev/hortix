import type { Catalogue } from '../types.ts';

export const deUsers: Catalogue['users'] = {
  new: 'Neuer Benutzer',
  empty: 'Keine Benutzer.',
  you: 'Sie',
  columns: { username: 'Benutzername', role: 'Rolle', status: 'Status', totp: 'Zwei-Faktor', created: 'Angelegt' },
  status: { active: 'Aktiv', disabled: 'Deaktiviert' },
  totp: { on: 'An', off: 'Aus' },
  form: {
    titleNew: 'Neuer Benutzer',
    titleEdit: 'Benutzer {name} bearbeiten',
    username: 'Benutzername',
    usernameInvalid: "1 bis 64 Zeichen: Buchstaben, Ziffern, '.', '_', '@' oder '-'.",
    password: 'Passwort',
    newPassword: 'Neues Passwort',
    newPasswordHint: 'Leer lassen, um das aktuelle Passwort zu behalten.',
    passwordTooShort: 'Mindestens {min} Zeichen.',
    role: 'Rolle',
    selfWarning: 'Das ist Ihr eigenes Konto: Eine Änderung von Rolle oder Passwort meldet Sie überall ab, auch in diesem Browser.',
    created: 'Benutzer {name} angelegt.',
    updated: 'Benutzer {name} gespeichert.',
  },
  disable: {
    button: 'Deaktivieren',
    title: 'Benutzer {name} deaktivieren?',
    message: '{name} kann sich nicht mehr anmelden, und alle Sitzungen enden.',
    selfMessage: 'Sie werden abgemeldet und können sich erst wieder anmelden, wenn ein anderer Admin Ihr Konto aktiviert.',
    done: 'Benutzer {name} deaktiviert.',
  },
  enable: { button: 'Aktivieren', done: 'Benutzer {name} aktiviert.' },
  delete: {
    title: 'Benutzer {name} löschen?',
    message: 'Der Benutzer und seine Sitzungen werden entfernt. Das Audit-Log behält seine Einträge.',
    selfMessage: 'Das ist Ihr eigenes Konto: Sie werden endgültig abgemeldet.',
    done: 'Benutzer {name} gelöscht.',
  },
  resetTotp: {
    button: 'Zwei-Faktor zurücksetzen',
    title: 'Zwei-Faktor für {name} zurücksetzen?',
    message: '{name} meldet sich nur mit dem Passwort an, bis Zwei-Faktor neu eingerichtet ist, und alle Sitzungen enden. Für einen verlorenen Authenticator.',
    done: 'Zwei-Faktor für {name} zurückgesetzt.',
  },
};
