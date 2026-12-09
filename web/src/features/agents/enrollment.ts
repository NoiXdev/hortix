// Enrollment token limits and the compose snippet of a new host. The limits
// mirror internal/api/agents.go (defaultTokenUses, min/maxTokenTTL); the
// hub checks them again.

export const MAX_TOKEN_USES = 1000;
const MIN_TTL_MS = 5 * 60_000;
const MAX_TTL_MS = 720 * 3_600_000;

/** The address the snippet shows while the hub has no public one. */
export const HUB_URL_PLACEHOLDER = 'hub.example.com:8443';

const UNIT_MS: Record<string, number> = { h: 3_600_000, m: 60_000, s: 1000 };

/** ttlMs reads a duration in Go's notation with h, m and s ("24h", "1h30m",
 *  "90m"); null for anything else. */
export function ttlMs(text: string): number | null {
  const s = text.trim();
  if (!/^(\d+[hms])+$/.test(s)) return null;
  let total = 0;
  for (const [, n, unit] of s.matchAll(/(\d+)([hms])/g)) total += Number(n) * UNIT_MS[unit];
  return total;
}

/** validTtl tells whether the hub accepts `text` as a token lifetime. */
export function validTtl(text: string): boolean {
  const ms = ttlMs(text);
  return ms !== null && ms >= MIN_TTL_MS && ms <= MAX_TTL_MS;
}

/** composeSnippet is the Docker Compose file that starts the agent on a new
 *  host with the token. An empty `hubUrl` (the hub has no public address)
 *  becomes the placeholder. */
export function composeSnippet({ version, hubUrl, token, name }: { version: string; hubUrl: string; token: string; name: string }): string {
  return [
    'services:',
    '  hortix-agent:',
    `    image: noixdev/hortix:${version}`,
    '    command: agent',
    '    restart: unless-stopped',
    '    stop_grace_period: 2m',
    `    hostname: ${name}`,
    '    environment:',
    `      HORTIX_HUB_URL: ${hubUrl || HUB_URL_PLACEHOLDER}`,
    `      HORTIX_ENROLL_TOKEN: ${token}`,
    `      HORTIX_AGENT_NAME: ${name}`,
    '    volumes:',
    '      - /var/run/docker.sock:/var/run/docker.sock',
    '      - hortix-agent:/var/lib/hortix',
    'volumes:',
    '  hortix-agent:',
    '',
  ].join('\n');
}
