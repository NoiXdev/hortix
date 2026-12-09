import { useT } from '../i18n/useT.ts';

export type Health = 'ok' | 'warning' | 'failed' | 'unknown';

// The four status tokens of brand/tokens.css. Gold is never a status.
const TOKEN: Record<Health, string> = {
  ok: 'var(--hx-ok)',
  warning: 'var(--hx-warn)',
  failed: 'var(--hx-fail)',
  unknown: 'var(--hx-unknown)',
};

/** StatusBadge shows a job's health: a dot and the label in its status
 *  colour. `label` replaces the health word where a status has its own (a
 *  notification delivery: sent, retrying, failed). */
export function StatusBadge({ health, label }: { health: Health; label?: string }) {
  const t = useT();
  const color = TOKEN[health];
  return (
    <span
      data-health={health}
      className="inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs font-semibold"
      style={{
        color,
        borderColor: `color-mix(in srgb, ${color} 35%, transparent)`,
        backgroundColor: `color-mix(in srgb, ${color} 10%, transparent)`,
      }}
    >
      <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: color }} aria-hidden="true" />
      {label ?? t(`status.${health}`)}
    </span>
  );
}
