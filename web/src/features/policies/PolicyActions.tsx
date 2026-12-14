import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import type { RefAgent } from '../../api/refs.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { DeleteDialog } from '../../ui/delete-dialog.tsx';
import { DuplicateDialog } from '../../ui/duplicate-dialog.tsx';
import { useToast } from '../../lib/toast.ts';
import { PolicyFormDialog } from './PolicyForm.tsx';

type Policy = components['schemas']['PolicyView'];
type Dialogs = 'edit' | 'duplicate' | 'delete' | null;

/** PolicyActions are the row buttons of one policy (admins only). A managed
 *  policy offers Duplicate (and Set as default, which the hub allows unless
 *  the config file claims the default) but no edit or delete. A refused
 *  set-default goes to `onError`, which the page shows as a banner. */
export function PolicyActions({
  policy,
  agents,
  onError,
}: {
  policy: Policy;
  agents: RefAgent[];
  onError: (err: unknown) => void;
}) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<Dialogs>(null);
  const close = () => setDialog(null);
  const invalidate = () => Promise.all(['policies', 'jobs', 'notifications'].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));

  const duplicate = useMutation({
    mutationFn: (name: string) => unwrap(api.POST('/api/v1/policies/{id}/duplicate', { params: { path: { id: policy.id } }, body: { name } })),
    onSuccess: async (_, name) => {
      await invalidate();
      toast.success(t('policies.duplicate.done', { name }));
      close();
    },
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/policies/{id}', { params: { path: { id: policy.id } } })),
    onSuccess: async () => {
      await invalidate();
      toast.success(t('policies.delete.done', { name: policy.name }));
      close();
    },
  });
  const makeDefault = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/policies/{id}/default', { params: { path: { id: policy.id } } })),
    onMutate: () => onError(null),
    onSuccess: async () => {
      await invalidate();
      toast.success(t('policies.defaultSet', { name: policy.name }));
    },
    onError,
  });

  return (
    <div className="flex justify-end gap-1.5">
      {!policy.default && (
        <Button variant="outline" loading={makeDefault.isPending} onClick={() => makeDefault.mutate()}>
          {t('policies.setDefault')}
        </Button>
      )}
      {!policy.managed && <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>}
      <Button variant="outline"
        onClick={() => {
          duplicate.reset();
          setDialog('duplicate');
        }}
      >
        {t('common.duplicate')}
      </Button>
      {!policy.managed && (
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
      {dialog === 'edit' && <PolicyFormDialog policy={policy} onClose={close} />}
      {dialog === 'duplicate' && (
        <DuplicateDialog
          title={t('policies.duplicate.title', { name: policy.name })}
          error={duplicate.error}
          busy={duplicate.isPending}
          onSubmit={(name) => duplicate.mutate(name)}
          onClose={close}
        />
      )}
      {dialog === 'delete' && (
        <DeleteDialog
          title={t('policies.delete.title', { name: policy.name })}
          name={policy.name}
          message={t('policies.delete.message')}
          error={remove.error}
          refs={{ kind: 'policy', agents }}
          busy={remove.isPending}
          onConfirm={() => remove.mutate()}
          onClose={close}
        />
      )}
    </div>
  );
}
