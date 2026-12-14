import { useT } from '../../i18n/useT.ts';
import { Badge } from '@noix-dev/brix-react';
import type { HostOption } from './wizardModel.ts';

/**
 * TargetStep picks the host the restore writes to, among the hosts on
 * which the job is present. The source host comes first and is the
 * default when it can be restored to; an offline or revoked host is shown
 * disabled with the reason.
 */
export function TargetStep({ job, options, value, onChange }: { job: string; options: readonly HostOption[]; value: string | null; onChange: (id: string) => void }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <h2 id="restore-target-legend" className="text-sm font-medium">
        {t('restores.wizard.target.legend')}
      </h2>
      <p className="text-xs text-muted-foreground">{t('restores.wizard.target.hint', { job })}</p>
      {options.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('restores.wizard.target.none', { job })}</p>
      ) : (
        <div role="radiogroup" aria-labelledby="restore-target-legend" className="flex flex-col gap-1.5">
          {options.map((o) => (
            <label key={o.id} className="flex items-center gap-2 text-sm has-[:disabled]:text-muted-foreground">
              <input
                type="radio"
                name="restore-target"
                value={o.id}
                checked={value === o.id}
                disabled={o.disabled !== null}
                onChange={() => onChange(o.id)}
              />
              <span>{o.name}</span>
              {o.source && <Badge>{t('restores.wizard.target.source')}</Badge>}
              {o.disabled && <Badge>{t(`restores.wizard.target.${o.disabled}`)}</Badge>}
            </label>
          ))}
        </div>
      )}
    </div>
  );
}
