import mark from '../brand/hortix-mark.svg';
import markLight from '../brand/hortix-mark-light.svg';

/** Mark is the Hortix mark in the colour mode's variant: brand/logo/hortix-mark-light.svg
 *  on light backgrounds, hortix-mark.svg under the dark class. Decorative: the
 *  wordmark or a heading next to it names it. */
export function Mark({ size = 28 }: { size?: number }) {
  return (
    <>
      <img src={markLight} alt="" width={size} height={size} className="shrink-0 dark:hidden" />
      <img src={mark} alt="" width={size} height={size} className="hidden shrink-0 dark:block" />
    </>
  );
}
