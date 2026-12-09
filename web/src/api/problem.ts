import type { components } from './schema';

/** The problem document (RFC 9457) the hub answers every error with; every
 * member may be missing (huma omits `type` when it is about:blank). A 409
 * for an item still in use adds `refs`, the items that reference it. */
export type Problem = Partial<components['schemas']['ErrorModel']> & { refs?: string[] };

/**
 * ApiError is what every failed API request throws (see client.ts): the
 * HTTP status plus the parts of the problem document a page shows.
 * `message` is the detail, so an ApiError reads well wherever an Error is
 * printed; pages show `problemMessage(err, fallback)` instead, which also
 * covers errors that are not ApiErrors (a network failure).
 */
export class ApiError extends Error {
  readonly status: number;
  readonly problem: Problem | undefined;
  /** Seconds from the Retry-After header of a 429, when there is one. */
  readonly retryAfter: number | undefined;

  constructor(status: number, problem: Problem | undefined, retryAfter?: number) {
    super(problem?.detail ?? problem?.title ?? `request failed with status ${status}`);
    this.name = 'ApiError';
    this.status = status;
    this.problem = problem;
    this.retryAfter = retryAfter;
  }

  get detail(): string | undefined {
    return this.problem?.detail;
  }

  /** What still references the item (409 in use); empty otherwise. */
  get refs(): string[] {
    return this.problem?.refs ?? [];
  }

  /** The field errors of a 422, as "location: message" lines. */
  get errors(): string[] {
    return (this.problem?.errors ?? []).flatMap((e) =>
      e.message ? [e.location ? `${e.location}: ${e.message}` : e.message] : [],
    );
  }
}

/** apiErrorFrom builds the ApiError of a failed response; a body that is
 * not a problem document (a proxy's HTML page) leaves `problem` empty. */
export async function apiErrorFrom(response: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await response.clone().json();
  } catch {
    body = undefined;
  }
  const problem = body !== null && typeof body === 'object' ? (body as Problem) : undefined;
  const header = response.headers.get('Retry-After');
  const retryAfter = header !== null && /^\d+$/.test(header) ? Number(header) : undefined;
  return new ApiError(response.status, problem, retryAfter);
}

/** isApiError tells an ApiError (of the given status) from anything else. */
export function isApiError(err: unknown, status?: number): err is ApiError {
  return err instanceof ApiError && (status === undefined || err.status === status);
}

/**
 * problemMessage is the text to show for a failed request: the problem's
 * detail, else its title, else `fallback` (a catalogue text). A network
 * failure has no problem document and gets the fallback too.
 */
export function problemMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) return err.problem?.detail || err.problem?.title || fallback;
  return fallback;
}
