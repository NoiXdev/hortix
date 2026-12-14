import { useFormat } from '../../i18n/format.ts';
import { useT } from '../../i18n/useT.ts';
import { Badge } from '@noix-dev/brix-react';
import { groupByService, hasGlobals, selectionReady, type Entry, type Selection } from './wizardModel.ts';

/**
 * SelectionStep chooses what to restore: everything, or entries ticked in
 * a list grouped by service (with kind and size). "Include database roles"
 * is offered only when the archive has a db-globals entry. Without known
 * contents only everything can be restored.
 */
export function SelectionStep({ entries, value, onChange }: { entries: readonly Entry[] | null; value: Selection; onChange: (sel: Selection) => void }) {
  const t = useT();
  const format = useFormat();
  const toggle = (path: string, on: boolean) =>
    onChange({ ...value, paths: on ? [...value.paths, path] : value.paths.filter((p) => p !== path) });
  const mode = entries ? value.mode : 'all';

  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-1.5 text-sm font-medium">{t('restores.wizard.selection.legend')}</legend>
      <label className="flex items-center gap-2 text-sm">
        <input type="radio" name="restore-selection" checked={mode === 'all'} onChange={() => onChange({ ...value, mode: 'all' })} />
        {t('restores.wizard.selection.all')}
      </label>
      {entries ? (
        <label className="flex items-center gap-2 text-sm">
          <input type="radio" name="restore-selection" checked={mode === 'paths'} onChange={() => onChange({ ...value, mode: 'paths' })} />
          {t('restores.wizard.selection.paths')}
        </label>
      ) : (
        <p className="text-sm text-muted-foreground">{t('restores.wizard.selection.onlyAll')}</p>
      )}
      {entries && mode === 'paths' && (
        <div className="ml-6 flex flex-col gap-3">
          {groupByService(entries).map(([service, group]) => (
            <fieldset key={service} className="flex flex-col gap-1.5">
              <legend className="mb-1 text-sm font-semibold">{service}</legend>
              {group.map((e) => (
                <label key={e.path} className="flex flex-wrap items-center gap-2 text-sm">
                  <input type="checkbox" value={e.path} checked={value.paths.includes(e.path)} onChange={(ev) => toggle(e.path, ev.currentTarget.checked)} />
                  <span className="break-all font-mono">{e.path}</span>
                  <Badge>{t(`restores.wizard.entryKind.${e.kind}`)}</Badge>
                  <span className="font-mono text-xs text-muted-foreground">{format.bytes(e.size)}</span>
                </label>
              ))}
            </fieldset>
          ))}
          {!selectionReady(value, entries) && <p className="text-sm text-destructive">{t('restores.wizard.selection.nothing')}</p>}
        </div>
      )}
      {hasGlobals(entries) && (
        <div className="flex flex-col gap-1">
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={value.includeGlobals} onChange={(e) => onChange({ ...value, includeGlobals: e.currentTarget.checked })} />
            {t('restores.wizard.selection.globals')}
          </label>
          {mode === 'paths' && <p className="ml-6 text-xs text-muted-foreground">{t('restores.wizard.selection.globalsHint')}</p>}
        </div>
      )}
    </fieldset>
  );
}
