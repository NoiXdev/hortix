import type { Catalogue } from '../types.ts';

export const deEncryption: Catalogue['encryption'] = {
  recipients: {
    title: 'Empfänger',
    hint: 'Jedes Archiv wird für alle diese age-Empfänger verschlüsselt.',
    empty: 'Keine Empfänger.',
  },
  reveal: {
    button: 'Privaten Hub-Schlüssel anzeigen',
    title: 'Privater Hub-Schlüssel',
    warning:
      'Der Schlüssel wird nur einmal angezeigt. Bewahren Sie ihn offline auf, z. B. in einem Passwort-Manager oder auf Papier: Ohne ihn lassen sich Archive nicht wiederherstellen, wenn der Hub verloren geht. Wer ihn hat, kann jedes Archiv entschlüsseln.',
    confirm: 'Schlüssel anzeigen',
    key: 'Privater Hub-Schlüssel',
    store: 'Bewahren Sie diesen Schlüssel jetzt offline auf. Er wird nicht noch einmal angezeigt.',
    alreadyShown: 'Der private Hub-Schlüssel wurde bereits angezeigt und kann nicht noch einmal angezeigt werden.',
    notKept: 'Der Hub bewahrt seinen privaten Schlüssel nicht auf, daher kann er nicht angezeigt werden.',
    done: 'Ich habe den Schlüssel gespeichert',
  },
};
