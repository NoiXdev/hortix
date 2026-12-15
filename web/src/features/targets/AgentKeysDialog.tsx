import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Dialog, FormField, Input, SelectField } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { agentsQuery } from '../../api/queries.ts';
import { useT } from '../../i18n/useT.ts';
import { useToast } from '../../lib/toast.ts';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import type { Target } from './targetModel.ts';

const EMPTY = { agent: '', accessKey: '', secretKey: '', user: '', privateKey: '' };

/**
 * AgentKeysDialog manages the hosts that have their own login for a target.
 * A host with one gets it in place of the target's shared login, so an admin
 * can give each host a key that only reaches its own archives. Keys are
 * write-only: the list shows which hosts have one, never the key. Admins
 * only; a config-managed target takes host keys too.
 */
export function AgentKeysDialog({ target, onClose }: { target: Target; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const agents = useQuery(agentsQuery);
  const [v, setV] = useState(EMPTY);
  const sftp = target.type === 'sftp';
  const keys = target.agent_keys ?? [];
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['targets'] });

  const save = useMutation({
    gcTime: 0,
    mutationFn: () => {
      const body = sftp
        ? { private_key: v.privateKey, ...(v.user.trim() ? { user: v.user.trim() } : {}) }
        : { access_key: v.accessKey, secret_key: v.secretKey };
      return unwrap(api.PUT('/api/v1/targets/{id}/agent-keys/{agent}', { params: { path: { id: target.id, agent: v.agent } }, body }));
    },
    onSuccess: async () => {
      const name = agents.data?.find((a) => a.id === v.agent)?.name ?? v.agent;
      setV(EMPTY);
      await refresh();
      toast.success(t('targets.agentKeys.saved', { agent: name }));
    },
  });
  const remove = useMutation({
    mutationFn: (agent: string) => unwrap(api.DELETE('/api/v1/targets/{id}/agent-keys/{agent}', { params: { path: { id: target.id, agent } } })),
    onSuccess: async () => {
      await refresh();
      toast.success(t('targets.agentKeys.removed'));
    },
    onError: (err) => toast.error(err),
  });

  const complete = v.agent !== '' && (sftp ? v.privateKey !== '' : v.accessKey !== '' && v.secretKey !== '');
  const set = (field: keyof typeof EMPTY) => ({
    value: v[field],
    onChange: (e: { target: { value: string } }) => setV((cur) => ({ ...cur, [field]: e.target.value })),
  });

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t('targets.agentKeys.title', { name: target.name })}
      size="md"
      persistent={save.isPending}
    >
      <div className="flex flex-col gap-4">
        <p className="text-sm text-muted-foreground">{t('targets.agentKeys.intro')}</p>
        {keys.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t('targets.agentKeys.none')}</p>
        ) : (
          <ul className="flex flex-col gap-1.5">
            {keys.map((k) => (
              <li key={k.agent_id} className="flex items-center justify-between gap-2">
                <span className="font-mono text-sm">{k.agent}</span>
                <Button variant="outline" disabled={remove.isPending} onClick={() => remove.mutate(k.agent_id)}>
                  {t('targets.agentKeys.remove')}
                </Button>
              </li>
            ))}
          </ul>
        )}
        <form
          noValidate
          className="flex flex-col gap-4 border-t pt-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (complete) save.mutate();
          }}
        >
          <ErrorBanner error={save.error} />
          <FormField id="agent-key-agent" label={t('targets.agentKeys.agent')} hint={t('targets.agentKeys.agentHint')}>
            {(field) => (
              <SelectField
                {...field.attrs}
                value={v.agent}
                disabled={!agents.data}
                onValueChange={(agent) => setV((cur) => ({ ...cur, agent }))}
                options={(agents.data ?? []).filter((a) => !a.revoked).map((a) => ({ value: a.id, label: a.name }))}
              />
            )}
          </FormField>
          {sftp ? (
            <>
              <FormField id="agent-key-user" label={t('targets.form.user')} hint={t('targets.agentKeys.userHint')}>
                {(field) => <Input {...field.attrs} className="font-mono" autoComplete="off" {...set('user')} />}
              </FormField>
              <SecretField multiline id="agent-key-private" label={t('targets.form.privateKey')} hint={t('targets.form.privateKeyHint')} isSet={false} {...set('privateKey')} />
            </>
          ) : (
            <>
              <SecretField id="agent-key-access" label={t('targets.form.accessKey')} isSet={false} {...set('accessKey')} />
              <SecretField id="agent-key-secret" label={t('targets.form.secretKey')} isSet={false} {...set('secretKey')} />
            </>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
            <Button type="submit" variant="default" disabled={!complete} loading={save.isPending}>
              {t('targets.agentKeys.save')}
            </Button>
          </div>
        </form>
      </div>
    </Dialog>
  );
}
