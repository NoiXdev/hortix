/** manifestRecipients reads the age recipients an archive was encrypted to
 *  from the manifest as a run's result carries it; null when the manifest
 *  does not record them (archives made before the field existed). */
export function manifestRecipients(manifest: unknown): string[] | null {
  if (manifest === null || typeof manifest !== 'object') return null;
  const raw = (manifest as { recipients?: unknown }).recipients;
  if (!Array.isArray(raw)) return null;
  return raw.filter((r): r is string => typeof r === 'string');
}
