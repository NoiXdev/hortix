import { useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Badge, Button, Callout, Card, FormField, Textarea } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { useToast } from '../../lib/toast.ts';
import { errorText } from '../../ui/errorText.ts';

type Encryption = components['schemas']['AgentEncryptionView'];

/** parseKeys reads the textarea: one key per line, blank lines dropped. */
function parseKeys(text: string): string[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l !== '');
}

/**
 * EncryptionKeysCard shows the keys a host's archives are encrypted to: the
 * hub-wide keys (read-only), the config file's keys of this host (managed,
 * not removable here) and the host's own keys, which an admin adds (one per
 * line) and removes. Saving replaces the own list, so only own keys are sent.
 */
export function EncryptionKeysCard({ id, encryption, canEdit }: { id: string; encryption: Encryption; canEdit: boolean }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  const own = encryption.keys.filter((k) => !k.managed).map((k) => k.recipient);

  const save = useMutation({
    mutationFn: (recipients: string[]) => unwrap(api.PUT('/api/v1/agents/{id}/recipients', { params: { path: { id } }, body: { recipients } })),
    onSuccess: async () => {
      toast.success(t('agents.keys.saved'));
      setText('');
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
    },
  });

  const add = (e: FormEvent) => {
    e.preventDefault();
    const added = parseKeys(text);
    if (added.length > 0) save.mutate([...own, ...added]);
  };
  const remove = (key: string) => save.mutate(own.filter((k) => k !== key));

  // A refused key names its field (recipients[i]); show those lines too.
  const refusal = save.error ? [errorText(save.error, t), ...(isApiError(save.error) ? save.error.errors : [])].join('\n') : undefined;

  return (
    <section aria-label={t('agents.keys.title')} className="flex flex-col gap-2">
      <div>
        <h2 className="text-base font-semibold">{t('agents.keys.title')}</h2>
        <p className="text-sm text-muted-foreground">{t('agents.keys.hint')}</p>
      </div>
      {encryption.problem && <Callout tone="warning">{encryption.problem}</Callout>}
      <Card className="flex flex-col gap-4 p-4">
        <ul className="flex flex-col gap-2">
          {encryption.hub_wide.map((k) => (
            <li key={`hub/${k}`} className="flex flex-wrap items-center gap-2">
              <Badge>{t('agents.keys.allHosts')}</Badge>
              <span className="break-all font-mono text-xs">{k}</span>
            </li>
          ))}
          {encryption.keys.map((k) => (
            <li key={`own/${k.recipient}`} className="flex flex-wrap items-center gap-2">
              {k.managed && <Badge>{t('agents.keys.managed')}</Badge>}
              <span className="min-w-0 flex-1 break-all font-mono text-xs">{k.recipient}</span>
              {canEdit && !k.managed && (
                <Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => remove(k.recipient)}>
                  {t('agents.keys.remove')}
                </Button>
              )}
            </li>
          ))}
        </ul>
        {encryption.hub_wide.length + encryption.keys.length === 0 && <p className="text-sm text-muted-foreground">{t('agents.keys.empty')}</p>}
        {canEdit && (
          <form onSubmit={add} className="flex flex-col items-start gap-2">
            <div className="w-full">
              <FormField id="agent-keys" label={t('agents.keys.addLabel')} hint={t('agents.keys.addHint')} error={refusal}>
                {(field) => <Textarea {...field.attrs} className="font-mono" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />}
              </FormField>
            </div>
            <Button type="submit" loading={save.isPending}>
              {t('agents.keys.add')}
            </Button>
          </form>
        )}
      </Card>
    </section>
  );
}
