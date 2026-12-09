import { execFileSync } from 'node:child_process';
import path from 'node:path';

/**
 * Builds bin/hortix once for the whole run, with the real SPA embedded
 * (`make build` builds web/dist first and swaps it in for the committed
 * placeholder around go build). Every test then starts its own hub from it
 * (fixtures.ts).
 */
export default function globalSetup(): void {
  execFileSync('make', ['build'], { cwd: path.resolve(import.meta.dirname, '..', '..'), stdio: 'inherit' });
}
