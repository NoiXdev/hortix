import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { useConfirm } from '../../lib/confirm.tsx';
import { DeleteDialog } from '../../ui/delete-dialog.tsx';
import { useToast } from '../../lib/toast.ts';
import { UserFormDialog } from './UserForm.tsx';

type User = components['schemas']['UserView'];

/**
 * UserActions are the row buttons of a user (the page is admin-only). A
 * config-managed user gets none but the two-factor reset, the way back in
 * for someone who lost their authenticator. The signed-in admin (`self`)
 * gets no reset either: the own TOTP goes off on the account page, through
 * DELETE /session/totp with the password, and the hub refuses it here.
 * Changes to the own account warn first,
 * since the hub ends its sessions; the next request then goes to login.
 * Refusals (the last admin) show the hub's reason: in the dialog for edit
 * and delete, in a toast that stays for the one-click actions.
 */
export function UserActions({ user, self }: { user: User; self: boolean }) {
  const t = useT();
  const toast = useToast();
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<'edit' | 'delete' | null>(null);
  const close = () => setDialog(null);
  const name = user.username;
  const path = { params: { path: { id: user.id } } };
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['users'] });

  const setDisabled = useMutation({
    mutationFn: (disabled: boolean) => unwrap(api.PUT('/api/v1/users/{id}', { ...path, body: { disabled } })),
    onSuccess: async (_, disabled) => {
      toast.success(t(disabled ? 'users.disable.done' : 'users.enable.done', { name }));
      await refresh();
    },
    onError: (err) => toast.error(err),
  });

  const resetTotp = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/users/{id}/totp', path)),
    onSuccess: async () => {
      toast.success(t('users.resetTotp.done', { name }));
      await refresh();
    },
    onError: (err) => toast.error(err),
  });

  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/users/{id}', path)),
    onSuccess: async () => {
      close();
      toast.success(t('users.delete.done', { name }));
      await refresh();
    },
  });

  const askDisable = async () => {
    const message = self ? t('users.disable.selfMessage') : t('users.disable.message', { name });
    if (await confirm({ title: t('users.disable.title', { name }), message, confirmLabel: t('users.disable.button'), destructive: true })) {
      setDisabled.mutate(true);
    }
  };

  const askReset = async () => {
    const label = t('users.resetTotp.button');
    if (await confirm({ title: t('users.resetTotp.title', { name }), message: t('users.resetTotp.message', { name }), confirmLabel: label, destructive: true })) {
      resetTotp.mutate();
    }
  };

  return (
    <div className="flex flex-wrap justify-end gap-1.5">
      {!user.managed && <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>}
      {!user.managed &&
        (user.disabled ? (
          <Button variant="outline" loading={setDisabled.isPending} onClick={() => setDisabled.mutate(false)}>
            {t('users.enable.button')}
          </Button>
        ) : (
          <Button variant="outline" loading={setDisabled.isPending} onClick={() => void askDisable()}>
            {t('users.disable.button')}
          </Button>
        ))}
      {user.totp_enabled && !self && (
        <Button variant="outline" loading={resetTotp.isPending} onClick={() => void askReset()}>
          {t('users.resetTotp.button')}
        </Button>
      )}
      {!user.managed && (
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
      {dialog === 'edit' && <UserFormDialog user={user} self={self} onClose={close} />}
      {dialog === 'delete' && (
        <DeleteDialog
          title={t('users.delete.title', { name })}
          name={name}
          message={self ? t('users.delete.selfMessage') : t('users.delete.message')}
          error={remove.error}
          busy={remove.isPending}
          onConfirm={() => remove.mutate()}
          onClose={close}
        />
      )}
    </div>
  );
}
