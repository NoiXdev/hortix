import type { Catalogue } from '../types.ts';

export const deAuth: Catalogue['auth'] = {
  username: 'Benutzername',
  password: 'Passwort',
  login: {
    title: 'Anmelden',
    submit: 'Anmelden',
    invalid: 'Benutzername oder Passwort ist falsch.',
    setupDone: 'Admin angelegt. Melden Sie sich an, um fortzufahren.',
  },
  totp: {
    title: 'Zwei-Faktor-Anmeldung',
    hint: 'Geben Sie den 6-stelligen Code aus Ihrer Authenticator-App ein.',
    code: 'Authenticator-Code',
    submit: 'Prüfen',
    codeFormat: 'Geben Sie den 6-stelligen Code ein.',
    wrongCode: 'Falscher Code.',
    expired: 'Die Anmeldung ist abgelaufen. Geben Sie Ihr Passwort erneut ein.',
    back: 'Zurück zur Anmeldung',
  },
  setup: {
    title: 'Ersten Admin anlegen',
    intro: 'Der Hub hat beim Start ein Setup-Token in sein Log geschrieben. Geben Sie es ein, um das erste Admin-Konto anzulegen.',
    token: 'Setup-Token',
    repeat: 'Passwort wiederholen',
    submit: 'Admin anlegen',
    passwordTooShort: 'Mindestens {min} Zeichen.',
    mismatch: 'Die Passwörter stimmen nicht überein.',
    badToken: 'Das Setup-Token ist ungültig. Kopieren Sie es aus dem Hub-Log.',
  },
};
