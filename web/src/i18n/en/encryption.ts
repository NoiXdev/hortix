export const enEncryption = {
  recipients: {
    title: 'Recipients',
    hint: 'Every archive is encrypted to all of these age recipients.',
    empty: 'No recipients.',
  },
  reveal: {
    button: 'Show hub private key',
    title: 'Hub private key',
    warning:
      'The key is shown only once. Store it offline, e.g. in a password manager or on paper: without it, archives cannot be restored if the hub is lost. Anyone who has it can decrypt every archive.',
    confirm: 'Show the key',
    key: 'Hub private key',
    store: 'Store this key offline now. It is not shown again.',
    alreadyShown: 'The hub private key was already shown and cannot be shown again.',
    notKept: 'The hub does not keep its private key, so it cannot be shown.',
    done: 'I have stored the key',
  },
};
