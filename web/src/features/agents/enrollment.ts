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

// yamlString writes `value` as a YAML double-quoted scalar for the compose
// file, so a value such as 123, true, 01 or [2001:db8::1]:8443 stays a
// string. Compose interpolates `$` even inside quotes, so it becomes `$$`.
// A JSON string is a YAML double-quoted scalar with the same escapes; JSON
// leaves DEL, the C1 controls, U+2028/U+2029 and the BOM raw, which YAML
// does not allow (or reads as line breaks), so they are escaped as \uXXXX.
export function yamlString(value: string): string {
  return JSON.stringify(value.replaceAll('$', () => '$$')).replace(
    /[\u007f-\u009f\u2028\u2029\ufeff]/g,
    (c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`,
  );
}

/** composeSnippet is the Docker Compose file that starts the agent on a new
 *  host with the token. An empty `hubUrl` (the hub has no public address)
 *  becomes the placeholder. The host name and the hub address are quoted;
 *  the token (base64url and dots) and the version are plain. */
export function composeSnippet({ version, hubUrl, token, name }: { version: string; hubUrl: string; token: string; name: string }): string {
  return [
    'services:',
    '  hortix-agent:',
    `    image: noixdev/hortix:${version}`,
    '    command: agent',
    '    restart: unless-stopped',
    '    stop_grace_period: 2m',
    `    hostname: ${yamlString(name)}`,
    '    environment:',
    `      HORTIX_HUB_URL: ${yamlString(hubUrl || HUB_URL_PLACEHOLDER)}`,
    `      HORTIX_ENROLL_TOKEN: ${token}`,
    `      HORTIX_AGENT_NAME: ${yamlString(name)}`,
    '    volumes:',
    '      - /var/run/docker.sock:/var/run/docker.sock',
    '      - hortix-agent:/var/lib/hortix',
    'volumes:',
    '  hortix-agent:',
    '',
  ].join('\n');
}
