import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import InboundBundles from '@/pages/groups/InboundBundles';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

afterEach(() => vi.restoreAllMocks());

it('requires a preview and sends the same members and token when saving', async () => {
  const bundle = {
    id: 7,
    name: 'Travel',
    paused: false,
    revision: 'one',
    clientIds: [1],
    inboundIds: [2],
  };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(
    new Msg(true, '', {
      bundles: [bundle],
      clients: [{ id: 1, email: 'alex', group: '' }],
      inbounds: [{ id: 2, tag: 'rome', remark: 'Rome', protocol: 'vless' }],
      pending: 0,
    }),
  );
  const send = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(
      new Msg(true, '', { attach: 1, detach: 0, affected: 1, token: 'preview-token' }),
    )
    .mockResolvedValueOnce(new Msg(true, '', { failed: 0, errors: [] }));
  renderWithProviders(<InboundBundles />);
  fireEvent.click(screen.getByRole('button', { name: 'Inbound bundles' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
  fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Europe' } });
  expect(send).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Preview changes' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
  await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
  const edited = { ...bundle, name: 'Europe' };
  expect(send.mock.calls[0]?.[1]).toEqual({ bundle: edited, delete: false });
  expect(send.mock.calls[1]?.[1]).toEqual({
    bundle: edited,
    delete: false,
    token: 'preview-token',
  });
  await screen.findByText('Success');
});
