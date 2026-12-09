export const enCredentials = {
  new: 'New credential',
  empty: 'No credentials yet.',
  columns: { id: 'ID', user: 'User', password: 'Password', usedBy: 'Used by' },
  passwordSet: 'Set',
  passwordMissing: 'Not set',
  form: {
    titleNew: 'New credential',
    titleEdit: 'Edit credential {id}',
    id: 'ID',
    idHint: 'The name a hortix.db.credential label refers to: lower-case letters, digits, _ and -.',
    idInvalid: 'Lower-case letters, digits, _ and -, starting with a letter or digit, up to 63 characters.',
    user: 'User',
    password: 'Password',
    created: 'Credential {id} created.',
    updated: 'Credential {id} saved.',
  },
  delete: { title: 'Delete credential {id}?', message: 'Jobs whose label names this credential can no longer dump their database.', done: 'Credential {id} deleted.' },
};
