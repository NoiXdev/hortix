import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { fieldIssues } from '../../api/fieldErrors.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { Button, Dialog, FormField, Input } from '@noix-dev/brix-react';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { SecretField } from '../../ui/secret-field.tsx';
import { bindText } from '../../lib/formBinding.ts';
import { useToast } from '../../lib/toast.ts';

type Credential = components['schemas']['CredentialView'];

// The id pattern of internal/api/credentials.go (createCredentialInput).
const ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,62}$/;

// The id is set on create only; the password is required on create, and
// on edit an empty field keeps the stored one.
function schema(t: TFunction, editing: boolean) {
  const required = t('common.required');
  return z.object({
    id: editing ? z.string() : z.string().trim().min(1, required).regex(ID_PATTERN, t('credentials.form.idInvalid')),
    user: z.string().trim().min(1, required),
    password: editing ? z.string() : z.string().min(1, required),
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

// The fields of a 422 the form renders an input for.
const FIELDS = ['id', 'user', 'password'];

/**
 * CredentialFormDialog creates (no `credential`) or edits a database
 * credential. The password is write-only: never prefilled, a stored one
 * shows as "set", and an empty field keeps it (it is left out of the PUT).
 * A refusal stays in the dialog with the input kept. The save mutation is
 * dropped from the cache as soon as the dialog closes (gcTime 0), so the
 * password in its variables does not linger.
 */
export function CredentialFormDialog({ credential, onClose }: { credential?: Credential; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const editing = credential !== undefined;
  const resolver = useMemo(() => zodResolver(schema(t, editing)), [t, editing]);
  const form = useForm<Values>({ resolver, defaultValues: { id: credential?.id ?? '', user: credential?.user ?? '', password: '' } });
  const {
    handleSubmit,
    formState: { errors },
  } = form;

  const save = useMutation({
    gcTime: 0,
    mutationFn: async (v: Values) => {
      if (credential) {
        const body = { user: v.user, ...(v.password ? { password: v.password } : {}) };
        await unwrap(api.PUT('/api/v1/credentials/{id}', { params: { path: { id: credential.id } }, body }));
      } else {
        await unwrap(api.POST('/api/v1/credentials', { body: { id: v.id, user: v.user, password: v.password } }));
      }
    },
    onSuccess: async (_, v) => {
      await queryClient.invalidateQueries({ queryKey: ['credentials'] });
      const id = credential?.id ?? v.id;
      toast.success(t(editing ? 'credentials.form.updated' : 'credentials.form.created', { id }));
      onClose();
    },
  });

  const issues = fieldIssues(save.error, FIELDS);
  const fieldError = (field: keyof Values) => errors[field]?.message ?? issues.fields[field];

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={editing ? t('credentials.form.titleEdit', { id: credential.id }) : t('credentials.form.titleNew')}
      size="md"
      persistent={save.isPending}
      hideClose={save.isPending}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {issues.unplaced && <ErrorBanner error={save.error} />}
        {!editing && (
          <FormField id="credential-id" label={t('credentials.form.id')} hint={t('credentials.form.idHint')} error={fieldError('id')}>
            {(field) => <Input {...field.attrs} className="font-mono" autoFocus autoComplete="off" {...bindText(form, 'id')} />}
          </FormField>
        )}
        <FormField id="credential-user" label={t('credentials.form.user')} error={fieldError('user')}>
          {(field) => <Input {...field.attrs} className="font-mono" autoFocus={editing} autoComplete="off" {...bindText(form, 'user')} />}
        </FormField>
        <SecretField
          id="credential-password"
          label={t('credentials.form.password')}
          isSet={credential?.password_set ?? false}
          error={fieldError('password')}
          {...bindText(form, 'password')}
        />
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant="default" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
