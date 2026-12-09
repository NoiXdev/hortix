import { isApiError } from './problem.ts';

/** The field messages of a refused request and what belongs to no field. */
export interface FieldIssues {
  /** Message by field path without indexes ("name", "schedule",
   *  "s3.bucket", "retention.keep_last", "targets"); the first one wins. */
  fields: Record<string, string>;
  /** Lines that name no field, plus the detail of any other failure. */
  rest: string[];
}

const LINE = /^(?:body\.)?([A-Za-z][\w.[\]]*): (.+)$/;

/**
 * fieldIssues splits a 422 into messages per field. The catalog answers
 * `detail: "name: required; schedule: invalid cron schedule: …"`; request
 * validation adds `errors` with a `body.<field>` location. Anything that is
 * not a 422 has no field; its `rest` is empty and the caller shows the
 * error as a whole.
 */
export function fieldIssues(err: unknown): FieldIssues {
  const issues: FieldIssues = { fields: {}, rest: [] };
  if (!isApiError(err, 422)) return issues;
  const lines = err.errors.length > 0 ? err.errors : (err.detail ?? '').split('; ').filter(Boolean);
  for (const line of lines) {
    const match = LINE.exec(line);
    if (!match) {
      issues.rest.push(line);
      continue;
    }
    const field = match[1].replace(/\[\d+\]/g, '');
    issues.fields[field] ??= match[2];
  }
  return issues;
}
