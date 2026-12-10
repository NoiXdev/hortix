import { useId, useRef, useState, type RefObject } from 'react';
import { Check, Copy } from 'lucide-react';
import { useT } from '../i18n/useT.ts';
import { cn } from '../lib/cn.ts';
import { Button } from './button.tsx';

type CopyState = 'idle' | 'copied' | 'failed';

// selectContents selects the text of `el` so the user can copy it by hand.
function selectContents(el: HTMLElement | null) {
  if (!el) return;
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
    el.select();
    return;
  }
  const selection = window.getSelection();
  if (!selection) return;
  const range = document.createRange();
  range.selectNodeContents(el);
  selection.removeAllRanges();
  selection.addRange(range);
}

/**
 * CopyButton copies `value` with the Clipboard API. Where that is missing
 * or refused (a page served over plain HTTP, a denied permission), it
 * selects the text of `selectTarget` instead and says how to copy it by
 * hand. `name` names what is copied ("Copy <name>" for screen readers).
 * The status line never repeats the value, so a secret is not announced.
 */
export function CopyButton({ value, name, selectTarget }: { value: string; name: string; selectTarget?: RefObject<HTMLElement | null> }) {
  const t = useT();
  const [state, setState] = useState<CopyState>('idle');

  async function copy() {
    try {
      if (!navigator.clipboard) throw new Error('clipboard unavailable');
      await navigator.clipboard.writeText(value);
      setState('copied');
    } catch {
      selectContents(selectTarget?.current ?? null);
      setState('failed');
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button aria-label={t('common.copyLabel', { name })} onClick={() => void copy()}>
        {state === 'copied' ? <Check className="h-4 w-4 text-success" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
        {t('common.copy')}
      </Button>
      {state !== 'idle' && (
        <span role="status" className={cn('text-xs', state === 'failed' ? 'text-warning' : 'text-muted-foreground')}>
          {state === 'copied' ? t('common.copied') : t('common.copyFailed')}
        </span>
      )}
    </div>
  );
}

/**
 * CopyBlock shows a value to copy (a one-time token or key, a snippet) in
 * mono under a label, with a CopyButton. The block is named by the label
 * (`getByLabelText(label)`) and focusable, so it can be selected by hand.
 * `wrap` breaks a long single-line value; without it, lines keep their
 * layout and scroll (YAML). Keep one-time values in the state of the dialog
 * that renders this, never in a cache.
 */
export function CopyBlock({ label, value, wrap = false }: { label: string; value: string; wrap?: boolean }) {
  const ref = useRef<HTMLPreElement>(null);
  const labelId = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <span id={labelId} className="text-sm font-medium">
        {label}
      </span>
      <pre
        ref={ref}
        aria-labelledby={labelId}
        tabIndex={0}
        className={cn(
          'max-h-80 overflow-auto rounded-md border border-border bg-background px-3 py-2 font-mono text-xs text-foreground select-all focus-visible:border-primary focus-visible:outline-none',
          wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre',
        )}
      >
        {value}
      </pre>
      <CopyButton value={value} name={label} selectTarget={ref} />
    </div>
  );
}
