/** formatDuration writes a length of time compactly: "840 ms", "1.5 s",
 *  "30 s", "1 min 30 s", "2 h 5 min". The units are the same in every
 *  language. */
export function formatDuration(ms: number): string {
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`;
  const seconds = ms / 1000;
  if (seconds < 60) return `${Number.isInteger(seconds) ? seconds : seconds.toFixed(1)} s`;
  const total = Math.round(seconds);
  const s = total % 60;
  const minutes = Math.floor(total / 60);
  if (minutes < 60) return s ? `${minutes} min ${s} s` : `${minutes} min`;
  const m = minutes % 60;
  const h = Math.floor(minutes / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

/** runDuration is the length of a run, or null while it has not finished. */
export function runDuration(run: { started_at: string; finished_at: string | null }): string | null {
  if (!run.finished_at) return null;
  return formatDuration(new Date(run.finished_at).getTime() - new Date(run.started_at).getTime());
}
