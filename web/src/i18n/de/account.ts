import type { Catalogue } from '../types.ts';

export const deAccount: Catalogue['account'] = {
  profile: { title: 'Profil', username: 'Benutzername', role: 'Rolle' },
  language: { title: 'Sprache', label: 'Sprache der Oberfläche', hint: 'Wird in diesem Browser gespeichert.' },
  wrongPassword: 'Das Passwort ist falsch.',
  password: {
    title: 'Passwort ändern',
    current: 'Aktuelles Passwort',
    new: 'Neues Passwort',
    repeat: 'Neues Passwort wiederholen',
    submit: 'Passwort ändern',
    wrongCurrent: 'Das aktuelle Passwort ist falsch.',
    tooShort: 'Mindestens {min} Zeichen.',
    mismatch: 'Die Passwörter stimmen nicht überein.',
    done: 'Passwort geändert. Ihre anderen Sitzungen wurden abgemeldet.',
  },
  totp: {
    title: 'Zwei-Faktor-Authentifizierung',
    enabled: 'Aktiv: Sie melden sich nach dem Passwort mit einem Code aus Ihrer Authenticator-App an.',
    disabled: 'Nicht aktiv: Sie melden sich nur mit dem Passwort an.',
    enable: 'Aktivieren',
    disable: 'Deaktivieren',
    setup: {
      title: 'Zwei-Faktor-Authentifizierung einrichten',
      loading: 'Geheimnis wird erzeugt…',
      scan: 'Scannen Sie den QR-Code mit Ihrer Authenticator-App oder geben Sie das Geheimnis von Hand ein. Bestätigen Sie dann mit Ihrem Passwort und dem aktuellen Code.',
      qr: 'QR-Code für die Authenticator-App',
      secret: 'Geheimnis',
      password: 'Passwort',
      code: 'Code aus der App',
      confirm: 'Aktivieren',
      wrongCode: 'Falscher Code. Prüfen Sie, ob die Uhrzeit Ihres Geräts stimmt, und geben Sie den aktuellen Code ein.',
      done: 'Zwei-Faktor-Authentifizierung ist aktiv. Ihre anderen Sitzungen wurden abgemeldet.',
    },
    off: {
      title: 'Zwei-Faktor-Authentifizierung deaktivieren',
      message: 'Bestätigen Sie mit Ihrem Passwort. Danach melden Sie sich nur mit dem Passwort an.',
      password: 'Passwort',
      confirm: 'Deaktivieren',
      done: 'Zwei-Faktor-Authentifizierung ist deaktiviert. Ihre anderen Sitzungen wurden abgemeldet.',
    },
  },
};
