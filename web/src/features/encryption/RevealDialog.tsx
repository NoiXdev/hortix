import { AlertTriangle } from 'lucide-react';
import { api, unwrap } from '../../api/client.ts';
import { isApiError } from '../../api/problem.ts';
import type { MessageKey } from '../../i18n/types.ts';
import { useT } from '../../i18n/useT.ts';
import { useHoldPage } from '../../lib/holdPage.ts';
import { useOneTimeRequest } from '../../lib/oneTimeRequest.ts';
import { Button, Dialog } from '@noix-dev/brix-react';
import { LabelledCopy } from '../../ui/labelled-copy.tsx';
import { ErrorBanner } from '../../ui/error-banner.tsx';

/** The 410 details of POST /encryption/reveal: a contract with
 * internal/api/system.go (reveal). Any other refusal shows its detail. */
const GONE: Record<string, MessageKey> = {
  'hub private key was already shown': 'encryption.reveal.alreadyShown',
  'hub private key is not kept': 'encryption.reveal.notKept',
};

/**
 * RevealDialog warns, then on confirmation shows the hub's private key
 * once (POST /encryption/reveal), with copy. The key lives only in this
 * dialog's state (useOneTimeRequest), never in a cache, storage or the URL.
 * From the request on, only its own button closes the dialog (Escape, a
 * press outside and route changes are refused, and there is no close
 * cross); closing unmounts it with the
 * key, and reopening asks again. The hub answers
 * a second reveal with a 410, shown as "already shown". Mount it
 * conditionally.
 */
export function RevealDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const reveal = useOneTimeRequest(() => unwrap(api.POST('/api/v1/encryption/reveal')));
  const gone = isApiError(reveal.error, 410) ? GONE[reveal.error.detail ?? ''] : undefined;
  const key = reveal.data?.identity;
  // From the request until "I have stored the key", nothing else closes the
  // dialog or leaves the page: the hub marks the key shown before it
  // answers, so a dropped answer would lose it for good.
  useHoldPage(reveal.holding);

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t('encryption.reveal.title')}
      persistent={reveal.holding}
      hideClose={reveal.holding}
    >
      {key ? (
        <div className="flex flex-col gap-4">
          <Warning>{t('encryption.reveal.store')}</Warning>
          <LabelledCopy label={t('encryption.reveal.key')} value={key} />
          <div className="flex justify-end">
            <Button variant="default" onClick={onClose}>
              {t('encryption.reveal.done')}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-4">
          <Warning>{t('encryption.reveal.warning')}</Warning>
          {gone ? (
            <p role="alert" className="rounded-md border border-border bg-background px-4 py-3 text-sm">
              {t(gone)}
            </p>
          ) : (
            <ErrorBanner error={reveal.error} />
          )}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={onClose} disabled={reveal.busy}>
              {gone ? t('common.close') : t('common.cancel')}
            </Button>
            {!gone && (
              <Button variant="destructive" loading={reveal.busy} onClick={() => reveal.run(undefined)}>
                {t('encryption.reveal.confirm')}
              </Button>
            )}
          </div>
        </div>
      )}
    </Dialog>
  );
}

function Warning({ children }: { children: string }) {
  return (
    <p className="flex gap-2 rounded-md border border-warning/40 bg-warning/10 px-4 py-3 text-sm">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden="true" />
      {children}
    </p>
  );
}
