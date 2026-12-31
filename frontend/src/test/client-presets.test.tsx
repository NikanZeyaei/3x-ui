import { presetNaming } from '@/pages/clients/ClientBulkAddModal';
import { expect, it, vi, afterEach } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { HttpUtil, Msg } from '@/utils';
import ClientPresets, { presetExpiry } from '@/pages/clients/ClientPresets';
import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());
const policy = {
  group: 'Basic',
  inboundIds: [1],
  flow: '',
  totalGB: 50,
  limitIp: 0,
  limitHwid: 2,
  reset: 0,
  resetDay: 0,
  resetWeekday: 0,
  resetMax: 0,
  trafficReset: 'never' as const,
  trafficResetDay: 1,
  days: 7,
  cutoff: 2000000000000,
  prefix: '',
  suffix: '',
};
it('resolves durations at application and keeps an explicit fixed cutoff', () => {
  expect(presetExpiry({ ...policy, start: 'first' }, 1000)).toBe(-604800000);
  expect(presetExpiry({ ...policy, start: 'now' }, 1000)).toBe(604801000);
  expect(presetExpiry({ ...policy, start: 'fixed' }, 1000)).toBe(policy.cutoff);
  expect(presetExpiry({ ...policy, start: 'never' }, 1000)).toBe(0);
});
it('saves only policy fields from a client form', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', []));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(false, '', null));
  renderWithProviders(
    <ClientPresets
      read={() => ({
        ...policy,
        expiryTime: -604800000,
        comment: 'private',
        uuid: 'secret',
        email: 'private',
      })}
      apply={vi.fn()}
      inbounds={[{ id: 1 }]}
    />,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Save as preset' }));
  fireEvent.change(await screen.findByPlaceholderText('Preset name'), {
    target: { value: 'Trial' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(post).toHaveBeenCalled());
  expect(post.mock.calls[0][1]).toEqual({
    id: 0,
    name: 'Trial',
    policy: { ...policy, start: 'first', cutoff: 0 },
  });
});

it('takes the active naming fields from Bulk Add', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', []));
  renderWithProviders(
    <ClientPresets
      read={() => ({
        ...policy,
        expiryTime: 0,
        emailMethod: 3,
        emailPrefix: 'west-',
        emailPostfix: '-trial',
      })}
      apply={vi.fn()}
      inbounds={[{ id: 1 }]}
    />,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Save as preset' }));
  expect(await screen.findByDisplayValue('west-')).toBeTruthy();
  expect(screen.getByDisplayValue('-trial')).toBeTruthy();
});
it('keeps the quantity or range and ignores an empty preset naming pattern', () => {
  const v = { emailMethod: 0, firstNum: 5, quantity: 50 };
  expect(presetNaming(v, '', '@vip')).toMatchObject({ emailMethod: 3, lastNum: 54 });
  expect(presetNaming({ ...v, emailMethod: 4 }, '', '')).toEqual({});
  expect(presetNaming({ ...v, emailMethod: 4 }, 'trial', '')).toEqual({
    emailMethod: 4,
    emailPrefix: 'trial',
    emailPostfix: '',
  });
});

it('requires explicit repair before loading a stale preset, excluding removed inbounds', async () => {
  const apply = vi.fn();
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(
    new Msg(true, '', [
      {
        id: 7,
        name: 'Old plan',
        policy: { ...policy, start: 'fixed', cutoff: 1, inboundIds: [1, 2] },
      },
    ]),
  );
  renderWithProviders(
    <ClientPresets
      read={() => ({ ...policy, expiryTime: 0 })}
      apply={apply}
      inbounds={[{ id: 1 }]}
    />,
  );
  fireEvent.mouseDown(screen.getByRole('combobox'));
  fireEvent.click(await screen.findByText('Old plan'));
  expect(apply).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByRole('button', { name: 'Edit preset' }));
  expect(apply).toHaveBeenCalledWith(
    expect.objectContaining({ inboundIds: [1], expiryTime: 0, totalGB: 50 }),
    '',
    '',
  );
});
