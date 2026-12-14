import { Badge, Tooltip } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';
import { useSession } from '../lib/session.ts';

/**
 * ManagedBadge marks an item the config file owns: "Managed by config ·
 * <path>" (path in mono, from GET /session), with a tooltip that says it is
 * read-only here. With `removed` (the file no longer lists it but it is
 * still in use) it reads "Removed from config, still in use". Targets,
 * policies and credentials share it.
 */
export function ManagedBadge({ removed = false }: { removed?: boolean }) {
  const t = useT();
  const { configPath: path } = useSession();
  if (removed) return <Badge>{t('common.managed.removed')}</Badge>;
  return (
    <Tooltip
      content={t('common.managed.hint')}
      trigger={
        <Badge tabIndex={0}>
          {t('common.managed.badge')}
          {path && (
            <>
              {' · '}
              <span className="font-mono">{path}</span>
            </>
          )}
        </Badge>
      }
    />
  );
}
