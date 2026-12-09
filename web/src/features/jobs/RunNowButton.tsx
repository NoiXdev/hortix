import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client.ts';
import { useT } from '../../i18n/useT.ts';
import { Button } from '../../ui/button.tsx';
import { useToast } from '../../ui/toastContext.ts';
import { runNowMessage } from './runNowMessage.ts';

/**
 * RunNowButton asks the hub to run the job now (admins only; the caller
 * decides). The hub answers 202 once the agent has the request; the run
 * list refetches. The spinner disables the button, so a double click sends
 * one request, and a failure is never retried.
 */
export function RunNowButton({ agent, job }: { agent: string; job: string }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const run = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/jobs/{agent}/{job}/run', { params: { path: { agent, job } } })),
    onSuccess: async () => {
      toast.success(t('jobPage.runNow.requested'));
      await queryClient.invalidateQueries({ queryKey: ['runs', agent, job] });
    },
    onError: (err) => toast.error(runNowMessage(err, t)),
  });
  return (
    <Button variant="primary" busy={run.isPending} onClick={() => run.mutate()}>
      {t('jobPage.runNow.button')}
    </Button>
  );
}
