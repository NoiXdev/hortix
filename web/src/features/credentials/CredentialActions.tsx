import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import type { RefAgent } from '../../api/refs.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { DeleteDialog } from '../../ui/delete-dialog.tsx';
import { useToast } from '../../lib/toast.ts';
import { CredentialFormDialog } from './CredentialForm.tsx';

type Credential = components['schemas']['CredentialView'];

/** CredentialActions are the row buttons of a UI-owned credential (admins
 *  only; the page renders none for a viewer or a managed credential). A
 *  refused delete lists the jobs that still use it, as links. */
export function CredentialActions({ credential, agents }: { credential: Credential; agents: RefAgent[] }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<'edit' | 'delete' | null>(null);
  const close = () => setDialog(null);

  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/credentials/{id}', { params: { path: { id: credential.id } } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['credentials'] });
      toast.success(t('credentials.delete.done', { id: credential.id }));
      close();
    },
  });

  return (
    <div className="flex justify-end gap-1.5">
      <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>
      <Button
        variant="destructive"
        onClick={() => {
          remove.reset();
          setDialog('delete');
        }}
      >
        {t('common.delete')}
      </Button>
      {dialog === 'edit' && <CredentialFormDialog credential={credential} onClose={close} />}
      {dialog === 'delete' && (
        <DeleteDialog
          title={t('credentials.delete.title', { id: credential.id })}
          name={credential.id}
          message={t('credentials.delete.message')}
          error={remove.error}
          refs={{ kind: 'credential', agents }}
          busy={remove.isPending}
          onConfirm={() => remove.mutate()}
          onClose={close}
        />
      )}
    </div>
  );
}
