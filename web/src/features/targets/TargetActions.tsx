import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { DeleteDialog } from '../../ui/delete-dialog.tsx';
import { DuplicateDialog } from '../../ui/duplicate-dialog.tsx';
import { useToast } from '../../lib/toast.ts';
import { AgentKeysDialog } from './AgentKeysDialog.tsx';
import { TargetFormDialog } from './TargetForm.tsx';

type Target = components['schemas']['TargetView'];
type Dialogs = 'edit' | 'duplicate' | 'delete' | 'keys' | null;

/** TargetActions are the row buttons of one target (admins only; the page
 *  does not render them for a viewer). A managed target offers Host keys
 *  and Duplicate only: the config file owns its settings. */
export function TargetActions({ target }: { target: Target }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<Dialogs>(null);
  const close = () => setDialog(null);
  const invalidate = () => Promise.all(['targets', 'policies'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));

  const duplicate = useMutation({
    mutationFn: (name: string) => unwrap(api.POST('/api/v1/targets/{id}/duplicate', { params: { path: { id: target.id } }, body: { name } })),
    onSuccess: async (_, name) => {
      await invalidate();
      toast.success(t('targets.duplicate.done', { name }));
      close();
    },
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/targets/{id}', { params: { path: { id: target.id } } })),
    onSuccess: async () => {
      await invalidate();
      toast.success(t('targets.delete.done', { name: target.name }));
      close();
    },
  });

  return (
    <div className="flex justify-end gap-1.5">
      {!target.managed && (
        <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>
      )}
      <Button variant="outline" onClick={() => setDialog('keys')}>{t('targets.agentKeys.open')}</Button>
      <Button variant="outline"
        onClick={() => {
          duplicate.reset();
          setDialog('duplicate');
        }}
      >
        {t('common.duplicate')}
      </Button>
      {!target.managed && (
        <Button
          variant="destructive"
          onClick={() => {
            remove.reset();
            setDialog('delete');
          }}
        >
          {t('common.delete')}
        </Button>
      )}
      {dialog === 'edit' && <TargetFormDialog target={target} onClose={close} />}
      {dialog === 'keys' && <AgentKeysDialog target={target} onClose={close} />}
      {dialog === 'duplicate' && (
        <DuplicateDialog
          title={t('targets.duplicate.title', { name: target.name })}
          error={duplicate.error}
          busy={duplicate.isPending}
          onSubmit={(name) => duplicate.mutate(name)}
          onClose={close}
        />
      )}
      {dialog === 'delete' && (
        <DeleteDialog
          title={t('targets.delete.title', { name: target.name })}
          message={t('targets.delete.message')}
          error={remove.error}
          refs={{ kind: 'target' }}
          busy={remove.isPending}
          onConfirm={() => remove.mutate()}
          onClose={close}
        />
      )}
    </div>
  );
}
