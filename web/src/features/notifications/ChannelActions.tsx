import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { useT } from '../../i18n/useT.ts';
import { Button } from '@noix-dev/brix-react';
import { DeleteDialog } from '../../ui/delete-dialog.tsx';
import { DuplicateDialog } from '../../ui/duplicate-dialog.tsx';
import { useToast } from '../../lib/toast.ts';
import { ChannelFormDialog } from './ChannelForm.tsx';
import type { Channel } from './channelModel.ts';

type Dialogs = 'edit' | 'duplicate' | 'delete' | null;

/** ChannelActions are the row buttons of one channel (admins only; the page
 *  does not render them for a viewer). A managed channel offers Send test and
 *  Duplicate only: the config file owns it. */
export function ChannelActions({ channel }: { channel: Channel }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [dialog, setDialog] = useState<Dialogs>(null);
  const close = () => setDialog(null);
  const invalidate = () => queryClient.invalidateQueries({ queryKey: ['notifications'] });

  // A failed send answers 502 with the (secret-free) error; the toast shows it.
  const test = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/notifications/{id}/test', { params: { path: { id: channel.id } } })),
    onSuccess: async () => {
      await invalidate();
      toast.success(t('notifications.test.done', { name: channel.name }));
    },
    onError: async (err) => {
      await invalidate();
      toast.error(err);
    },
  });
  const duplicate = useMutation({
    mutationFn: (name: string) => unwrap(api.POST('/api/v1/notifications/{id}/duplicate', { params: { path: { id: channel.id } }, body: { name } })),
    onSuccess: async (_, name) => {
      await invalidate();
      toast.success(t('notifications.duplicate.done', { name }));
      close();
    },
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE('/api/v1/notifications/{id}', { params: { path: { id: channel.id } } })),
    onSuccess: async () => {
      await Promise.all([invalidate(), queryClient.invalidateQueries({ queryKey: ['policies'] })]);
      toast.success(t('notifications.delete.done', { name: channel.name }));
      close();
    },
  });

  return (
    <div className="flex justify-end gap-1.5">
      <Button variant="outline" loading={test.isPending} onClick={() => test.mutate()}>
        {t('notifications.test.action')}
      </Button>
      {!channel.managed && <Button variant="outline" onClick={() => setDialog('edit')}>{t('common.edit')}</Button>}
      <Button variant="outline"
        onClick={() => {
          duplicate.reset();
          setDialog('duplicate');
        }}
      >
        {t('common.duplicate')}
      </Button>
      {!channel.managed && (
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
      {dialog === 'edit' && <ChannelFormDialog channel={channel} onClose={close} />}
      {dialog === 'duplicate' && (
        <DuplicateDialog
          title={t('notifications.duplicate.title', { name: channel.name })}
          error={duplicate.error}
          busy={duplicate.isPending}
          onSubmit={(name) => duplicate.mutate(name)}
          onClose={close}
        />
      )}
      {dialog === 'delete' && (
        <DeleteDialog
          title={t('notifications.delete.title', { name: channel.name })}
          name={channel.name}
          message={t('notifications.delete.message')}
          error={remove.error}
          refs={{ kind: 'channel' }}
          busy={remove.isPending}
          onConfirm={() => remove.mutate()}
          onClose={close}
        />
      )}
    </div>
  );
}
