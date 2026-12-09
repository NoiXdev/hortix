import { isApiError } from './problem.ts';

/** The field messages of a refused request and what belongs to no field. */
export interface FieldIssues {
  /** Message by field path without indexes ("name", "schedule",
   *  "s3.bucket", "retention.keep_last", "targets"); the first one wins. */
  fields: Record<string, string>;
  /** Lines that name no field, plus the detail of any other failure. */
  rest: string[];
  /** The form must show the error as a whole: something failed that no
   *  rendered field explains (not a 422, a line for an unknown field, or a
   *  422 without lines). */
  unplaced: boolean;
}

const LINE = /^(?:body\.)?([A-Za-z][\w.[\]]*): (.+)$/;

/**
 * fieldIssues splits a 422 into messages per field. The catalog answers
 * `detail: "name: required; schedule: invalid cron schedule: …"`; request
 * validation adds `errors` with a `body.<field>` location. Anything that is
 * not a 422, and any line for a field not in `known` (the fields the form
 * renders), is `unplaced`: the caller shows the error as a whole.
 */
export function fieldIssues(err: unknown, known: readonly string[]): FieldIssues {
  const issues: FieldIssues = { fields: {}, rest: [], unplaced: false };
  if (!err) return issues;
  if (!isApiError(err, 422)) return { ...issues, unplaced: true };
  const lines = err.errors.length > 0 ? err.errors : (err.detail ?? '').split('; ').filter(Boolean);
  for (const line of lines) {
    const match = LINE.exec(line);
    const field = match?.[1].replace(/\[\d+\]/g, '');
    if (!match || !field || !known.includes(field)) {
      issues.rest.push(line);
      continue;
    }
    issues.fields[field] ??= match[2];
  }
  issues.unplaced = lines.length === 0 || issues.rest.length > 0;
  return issues;
}
