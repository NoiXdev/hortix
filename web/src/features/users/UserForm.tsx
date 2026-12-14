import { useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { zodResolver } from '@hookform/resolvers/zod';
import { z } from 'zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle } from 'lucide-react';
import { api, unwrap } from '../../api/client.ts';
import type { components } from '../../api/schema';
import { useT } from '../../i18n/useT.ts';
import type { TFunction } from '../../i18n/types.ts';
import { Button } from '@noix-dev/brix-react';
import { Dialog } from '../../ui/dialog.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';
import { Field, Input, Select } from '../../ui/field.tsx';
import { useToast } from '../../lib/toast.ts';
import { MIN_PASSWORD_LENGTH } from '../auth/SetupPage.tsx';
import { userIssues } from './userIssues.ts';

type User = components['schemas']['UserView'];
type UserUpdate = components['schemas']['UpdateUserInputBody'];

// config.UsernameRule: 1-64 characters of A-Z, a-z, 0-9, '.', '_', '@' or '-'.
const USERNAME = /^[A-Za-z0-9._@-]{1,64}$/;
const ROLES = ['viewer', 'admin'] as const;

// The username is set on create only. The password is required on create;
// on edit an empty field keeps the stored one.
function schema(t: TFunction, editing: boolean) {
  const tooShort = t('users.form.passwordTooShort', { min: MIN_PASSWORD_LENGTH });
  return z.object({
    username: editing ? z.string() : z.string().trim().min(1, t('common.required')).regex(USERNAME, t('users.form.usernameInvalid')),
    password: editing ? z.string().refine((v) => v === '' || v.length >= MIN_PASSWORD_LENGTH, tooShort) : z.string().min(MIN_PASSWORD_LENGTH, tooShort),
    role: z.enum(ROLES),
  });
}

type Values = z.infer<ReturnType<typeof schema>>;

/**
 * UserFormDialog creates (no `user`) or edits a hub user: the role and a new
 * password. The password is write-only and never prefilled; an empty one
 * keeps it, and only what changed is sent. A refusal (a taken username, the
 * last admin) stays in the dialog with the input kept. For the own account
 * (`self`) it warns first: the hub ends every session of a user whose role
 * or password changes, this one included, and the next request then sends
 * the browser to the login page. The save mutation is dropped from the
 * cache once the dialog closes (gcTime 0), with the password it carried.
 */
export function UserFormDialog({ user, self = false, onClose }: { user?: User; self?: boolean; onClose: () => void }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const editing = user !== undefined;
  const resolver = useMemo(() => zodResolver(schema(t, editing)), [t, editing]);
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm<Values>({ resolver, defaultValues: { username: user?.username ?? '', password: '', role: user?.role ?? 'viewer' } });

  const save = useMutation({
    gcTime: 0,
    mutationFn: async (v: Values) => {
      if (!user) {
        await unwrap(api.POST('/api/v1/users', { body: { username: v.username, password: v.password, role: v.role } }));
        return;
      }
      const body: UserUpdate = {};
      if (v.role !== user.role) body.role = v.role;
      if (v.password) body.password = v.password;
      if (Object.keys(body).length > 0) await unwrap(api.PUT('/api/v1/users/{id}', { params: { path: { id: user.id } }, body }));
    },
    onSuccess: async (_, v) => {
      await queryClient.invalidateQueries({ queryKey: ['users'] });
      toast.success(t(editing ? 'users.form.updated' : 'users.form.created', { name: user?.username ?? v.username }));
      onClose();
    },
  });

  const issues = userIssues(save.error);
  const fieldError = (field: keyof Values) => errors[field]?.message ?? issues.fields[field] ?? null;

  return (
    <Dialog
      open
      onClose={onClose}
      dismissible={!save.isPending}
      title={editing ? t('users.form.titleEdit', { name: user.username }) : t('users.form.titleNew')}
    >
      <form onSubmit={handleSubmit((v) => save.mutate(v))} noValidate className="flex flex-col gap-4">
        {self && (
          <p className="flex gap-2 rounded-md border border-warning/40 bg-warning/10 px-4 py-3 text-sm">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden="true" />
            {t('users.form.selfWarning')}
          </p>
        )}
        {issues.unplaced && <ErrorBanner error={save.error} />}
        {!editing && (
          <Field id="user-username" label={t('users.form.username')} error={fieldError('username')}>
            <Input id="user-username" mono autoFocus autoComplete="off" spellCheck={false} {...register('username')} />
          </Field>
        )}
        <Field
          id="user-password"
          label={editing ? t('users.form.newPassword') : t('users.form.password')}
          hint={editing ? t('users.form.newPasswordHint') : undefined}
          error={fieldError('password')}
        >
          <Input id="user-password" type="password" autoComplete="new-password" {...register('password')} />
        </Field>
        <Field id="user-role" label={t('users.form.role')} error={fieldError('role')}>
          <Select id="user-role" {...register('role')}>
            {ROLES.map((role) => (
              <option key={role} value={role}>
                {t(`shell.roles.${role}`)}
              </option>
            ))}
          </Select>
        </Field>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose} disabled={save.isPending}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" variant="default" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
