import { useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { useT } from '../../i18n/useT.ts';
import { Button } from '../../ui/button.tsx';
import { errorText } from '../../ui/errorText.ts';
import { Field, Input } from '../../ui/field.tsx';
import { useToast } from '../../ui/toastContext.ts';

/** RenameForm is the inline rename of a host (admins only; the caller
 *  decides). It keeps its input and shows the refusal when the hub says no. */
export function RenameForm({ id, name, onDone }: { id: string; name: string; onDone: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [value, setValue] = useState(name);
  const rename = useMutation({
    mutationFn: () => unwrap(api.PUT('/api/v1/agents/{id}', { params: { path: { id } }, body: { name: value.trim() } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['agents'] });
      await queryClient.invalidateQueries({ queryKey: ['jobs'] });
      toast.success(t('agents.renamed'));
      onDone();
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    rename.mutate();
  };

  return (
    <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
      <div className="w-64">
        <Field id="agent-name" label={t('agents.nameLabel')} error={rename.error ? errorText(rename.error, t) : null}>
          <Input id="agent-name" value={value} onChange={(e) => setValue(e.target.value)} autoFocus />
        </Field>
      </div>
      <Button type="submit" variant="primary" busy={rename.isPending}>
        {t('common.save')}
      </Button>
      <Button variant="ghost" onClick={onDone}>
        {t('common.cancel')}
      </Button>
    </form>
  );
}
