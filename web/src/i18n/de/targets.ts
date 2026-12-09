import type { Catalogue } from '../types.ts';

export const deTargets: Catalogue['targets'] = {
  new: 'Neues Ziel',
  empty: 'Noch keine Ziele.',
  columns: { name: 'Name', type: 'Typ', size: 'Größe der letzten Backups', usedBy: 'Verwendet von' },
  type: { s3: 'S3' },
  form: {
    titleNew: 'Neues Ziel',
    titleEdit: 'Ziel {name} bearbeiten',
    name: 'Name',
    endpoint: 'Endpunkt',
    endpointHint: 'Für Amazon S3 leer lassen.',
    region: 'Region',
    bucket: 'Bucket',
    prefix: 'Präfix',
    pathStyle: 'Path-Style-Adressierung verwenden',
    insecure: 'Unverschlüsseltes HTTP erlauben (unsicher)',
    accessKey: 'Access Key',
    secretKey: 'Secret Key',
    created: 'Ziel {name} angelegt.',
    updated: 'Ziel {name} gespeichert.',
  },
  duplicate: { title: 'Ziel {name} duplizieren', done: 'Ziel {name} angelegt.' },
  delete: { title: 'Ziel {name} löschen?', message: 'Das Ziel wird aus dem Hub entfernt. Bereits hochgeladene Archive bleiben dort liegen.', done: 'Ziel {name} gelöscht.' },
};
