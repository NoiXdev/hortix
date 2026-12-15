import { useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Badge, Button, Callout, Card, FormField, Textarea } from '@noix-dev/brix-react';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { useConfirm } from '../../lib/confirm.tsx';
import { useToast } from '../../lib/toast.ts';
import { errorText } from '../../ui/errorText.ts';

type Encryption = components['schemas']['AgentEncryptionView'];

/** keyLines maps each key of the textarea (one per line, blank lines
 *  dropped) to the first textarea line it stands on, counted from 1. */
function keyLines(text: string): Map<string, number> {
  const lines = new Map<string, number>();
  text.split('\n').forEach((l, i) => {
    const key = l.trim();
    if (key !== '' && !lines.has(key)) lines.set(key, i + 1);
  });
  return lines;
}

/** refusalLines turns a 422 into lines the user can match to what they
 *  pasted: `recipients[i]` counts into the list sent (own keys, then the
 *  pasted ones), so an index past the own keys becomes "Line N" of the
 *  pasted text (lineLabel words it). The hub's message arrives as the detail
 *  or as errors[]. */
function refusalLines(err: unknown, sent: string[], own: number, lineOf: Map<string, number>, fallback: string, lineLabel: (n: number) => string): string[] {
  const raw = isApiError(err) && err.errors.length > 0 ? err.errors : [(isApiError(err) ? err.detail : undefined) ?? fallback];
  const lines = raw.flatMap((r) => r.split('\n')).map((line) =>
    line.replace(/(?:body\.)?recipients\[(\d+)\]/g, (whole, n: string) => {
      const i = Number(n);
      if (i < own || i >= sent.length) return whole;
      const at = lineOf.get(sent[i]);
      return at !== undefined ? lineLabel(at) : whole;
    }),
  );
  return [...new Set(lines)];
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
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  // The textarea's key lines as they were when last submitted, so a refusal
  // keeps naming the right line while the user edits.
  const [submitted, setSubmitted] = useState<Map<string, number>>(new Map());
  const own = encryption.keys.filter((k) => !k.managed).map((k) => k.recipient);

  const save = useMutation({
    mutationFn: (recipients: string[]) => unwrap(api.PUT('/api/v1/agents/{id}/recipients', { params: { path: { id } }, body: { recipients } })),
    onSuccess: async () => {
      toast.success(t('agents.keys.saved'));
      setText('');
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
    },
  });

  const listed = new Set([...encryption.hub_wide, ...encryption.keys.map((k) => k.recipient)]);
  const add = (e: FormEvent) => {
    e.preventDefault();
    // Keys already listed (hub-wide, config or own) are not added twice.
    const lineOf = keyLines(text);
    const added = [...lineOf.keys()].filter((k) => !listed.has(k));
    if (added.length > 0) {
      setSubmitted(lineOf);
      save.mutate([...own, ...added]);
    }
  };
  const remove = async (key: string) => {
    const ok = await confirm({ title: t('agents.keys.removeTitle'), message: t('agents.keys.removeMessage'), confirmLabel: t('agents.keys.remove'), destructive: true });
    if (ok) save.mutate(own.filter((k) => k !== key));
  };

  const refusal = save.error ? refusalLines(save.error, save.variables ?? [], own.length, submitted, errorText(save.error, t), (n) => t('agents.keys.line', { n })).join('\n') : undefined;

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
            <li key={`${k.managed ? 'cfg' : 'own'}/${k.recipient}`} className="flex flex-wrap items-center gap-2">
              {k.managed && <Badge>{t('agents.keys.managed')}</Badge>}
              <span className="min-w-0 flex-1 break-all font-mono text-xs">{k.recipient}</span>
              {canEdit && !k.managed && (
                <Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => void remove(k.recipient)}>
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
