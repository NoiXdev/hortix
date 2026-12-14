import { useId } from 'react';
import { CodeSnippet, CopyField } from '@noix-dev/brix-react';
import { useT } from '../i18n/useT.ts';

// A long single-line value (a token, a key) wraps inside the field instead of
// being cut off with an ellipsis, so it can be read and selected whole.
const WRAP =
  '[&_[data-slot=copy-field-box]]:h-auto [&_[data-slot=copy-field-box]]:py-1.5 [&_[data-slot=copy-field-value]]:break-all [&_[data-slot=copy-field-value]]:whitespace-normal';

/**
 * LabelledCopy shows a value to copy (a one-time token or key, a snippet)
 * under a label, with Brix's copy button. The block is named by the label
 * (`getByLabelText(label)`). `snippet` shows several lines as code (YAML);
 * otherwise the value is a single line, wrapped when it is long. Keep
 * one-time values in the state of the dialog that renders this, never in a
 * cache.
 */
export function LabelledCopy({ label, value, snippet = false }: { label: string; value: string; snippet?: boolean }) {
  const t = useT();
  const labelId = useId();
  const copyLabel = t('common.copyLabel', { name: label });
  return (
    <div className="flex flex-col gap-1.5">
      <span id={labelId} className="text-sm font-medium">
        {label}
      </span>
      {snippet ? (
        <CodeSnippet code={value} label={copyLabel} aria-labelledby={labelId} />
      ) : (
        <CopyField value={value} label={copyLabel} aria-labelledby={labelId} className={WRAP} />
      )}
    </div>
  );
}
