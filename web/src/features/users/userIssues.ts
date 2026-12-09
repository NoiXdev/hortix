import { fieldIssues } from '../../api/fieldErrors.ts';
import { isApiError } from '../../api/problem.ts';

/** The fields of the user form. */
export const USER_FIELDS = ['username', 'password', 'role'] as const;
export type UserField = (typeof USER_FIELDS)[number];

export interface UserIssues {
  /** The hub's message by field. */
  fields: Partial<Record<UserField, string>>;
  /** Something no field explains (the last admin, a managed user, the hub
   *  unreachable): the form shows the error as a whole. */
  unplaced: boolean;
}

/**
 * userIssues places a refused user save next to its field. The hub answers
 * a taken username with a 409 and a bad username, password or role with a
 * 422 whose detail starts with the field's name (internal/api/users.go
 * userErr); request validation answers with huma `errors` (fieldIssues).
 */
export function userIssues(err: unknown): UserIssues {
  if (!err) return { fields: {}, unplaced: false };
  if (isApiError(err) && err.errors.length === 0) {
    const detail = err.detail ?? '';
    if (err.status === 409 && detail === 'username already exists') return { fields: { username: detail }, unplaced: false };
    const field = USER_FIELDS.find((f) => detail.startsWith(`${f} `));
    if (err.status === 422 && field) return { fields: { [field]: detail }, unplaced: false };
  }
  const issues = fieldIssues(err, USER_FIELDS);
  return { fields: issues.fields, unplaced: issues.unplaced };
}
