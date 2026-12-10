/**
 * Brix ships its React components as TypeScript source, and guards their
 * development warnings with `process.env.NODE_ENV`, which Vite replaces at
 * build time. Only that one field is declared, so the app's own code gets
 * no Node globals. (The test project has the full Node types instead.)
 */
declare const process: { env: { NODE_ENV?: string } };
