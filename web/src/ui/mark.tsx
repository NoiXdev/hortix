import mark from '../brand/hortix-mark.svg';

/** Mark is the Hortix mark (brand/logo/hortix-mark.svg, for dark
 *  backgrounds). Decorative: the wordmark or a heading next to it names it. */
export function Mark({ size = 28 }: { size?: number }) {
  return <img src={mark} alt="" width={size} height={size} className="shrink-0" />;
}
