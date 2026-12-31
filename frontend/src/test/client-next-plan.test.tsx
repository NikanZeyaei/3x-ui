import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';

import NextPlanButton from '@/pages/clients/NextPlanButton';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());

const state = {
  clientId: 3,
  plan: null,
  total: 1024 ** 3,
  used: 0,
  expiry: 0,
  enabled: true,
  recurring: false,
};

it('queues the displayed terms for the loaded account and refetches the pending plan', async () => {
  const plan = { id: 'v1', bytes: 100 * 1024 ** 3, days: 30, carry: true, firstUse: false };
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', state))
    .mockResolvedValue(new Msg(true, '', { ...state, plan }));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', null));
  renderWithProviders(<NextPlanButton email="alex" zIndex={1100} onActivated={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: 'Next plan' }));
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Carry over unused traffic' }));
  fireEvent.click(screen.getByRole('button', { name: 'Queue plan' }));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/clients/nextPlan',
      {
        email: 'alex',
        clientId: 3,
        expectedId: '',
        action: 'queue',
        bytes: plan.bytes,
        days: 30,
        carry: true,
        firstUse: false,
      },
      expect.anything(),
    ),
  );
  expect(
    (await screen.findByRole('button', { name: 'Activate now' })).hasAttribute('disabled'),
  ).toBe(false);
});

it('does not allow activation of a paused account', async () => {
  const plan = { id: 'v1', bytes: 1024 ** 3, days: 1, carry: false, firstUse: true };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(
    new Msg(true, '', { ...state, enabled: false, plan }),
  );
  renderWithProviders(<NextPlanButton email="alex" zIndex={1100} onActivated={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: 'Next plan' }));
  expect(
    (await screen.findByRole('button', { name: 'Activate now' })).hasAttribute('disabled'),
  ).toBe(true);
});
