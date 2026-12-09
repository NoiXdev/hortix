export const enAuth = {
  username: 'Username',
  password: 'Password',
  login: {
    title: 'Sign in',
    submit: 'Sign in',
    invalid: 'Wrong username or password.',
    setupDone: 'Admin created. Sign in to continue.',
  },
  totp: {
    title: 'Two-factor authentication',
    hint: 'Enter the 6-digit code from your authenticator app.',
    code: 'Authenticator code',
    submit: 'Verify',
    wrongCode: 'Wrong code.',
    expired: 'The sign-in has expired. Enter your password again.',
    back: 'Back to sign in',
  },
  setup: {
    title: 'Create the first admin',
    intro: 'The hub wrote a setup token to its log when it started. Enter it to create the first admin account.',
    token: 'Setup token',
    repeat: 'Repeat password',
    submit: 'Create admin',
    passwordTooShort: 'At least {min} characters.',
    mismatch: 'The passwords do not match.',
    badToken: 'The setup token is not valid. Copy it from the hub log.',
  },
};
