import { useQuery } from '@tanstack/react-query';
import { useT } from '../i18n/useT.ts';
import { statusQuery } from '../lib/status.ts';
import { Badge } from './badge.tsx';

/**
 * ManagedBadge marks an item the config file owns: "Managed by config ·
 * <path>" (path in mono, from GET /status). With `removed` (the file no
 * longer lists it but it is still in use) it reads "Removed from config,
 * still in use". Targets, policies and credentials share it.
 */
export function ManagedBadge({ removed = false }: { removed?: boolean }) {
  const t = useT();
  const path = useQuery(statusQuery).data?.config_path;
  if (removed) return <Badge>{t('common.managed.removed')}</Badge>;
  return (
    <Badge>
      {t('common.managed.badge')}
      {path && (
        <>
          {' · '}
          <span className="font-mono">{path}</span>
        </>
      )}
    </Badge>
  );
}
