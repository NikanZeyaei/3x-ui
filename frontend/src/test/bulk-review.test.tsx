import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { HttpUtil, Msg } from '@/utils';
import BulkReview from '@/pages/clients/BulkReview';
import { renderWithProviders } from './test-utils';
afterEach(() => vi.restoreAllMocks());
it('reviews a clear before sending the bound confirmation', async () => {
  const before = {
    total: 1024 ** 3,
    expiry: 0,
    group: '',
    devices: 0,
    interval: 0,
    day: 0,
    weekday: 0,
  };
  const row = {
    email: 'alex',
    queuedPlan: true,
    before,
    after: { ...before, total: 0 },
    status: 'change',
  };
  const review = { rows: [row], until: 42, token: 'review' };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', review))
    .mockResolvedValueOnce(new Msg(true, '', { pending: true }))
    .mockResolvedValue(new Msg(true, '', { ...review, rows: [{ ...row, status: 'applied' }] }));
  const done = vi.fn();
  renderWithProviders(<BulkReview target={{ emails: ['alex'] }} done={done} close={vi.fn()} />);
  fireEvent.mouseDown(screen.getAllByRole('combobox')[0]);
  fireEvent.click(await screen.findByText('Clear'));
  fireEvent.click(screen.getByRole('button', { name: 'Preview changes' }));
  const confirm = await screen.findByText('Apply changes (1)', {}, { timeout: 5000 });
  expect(post.mock.calls[0][1]).toEqual({ emails: ['alex'], patch: { total: 0 } });
  expect(screen.getByText(/Queued plan/)).toBeTruthy();
  expect(done).not.toHaveBeenCalled();
  fireEvent.click(confirm);
  await waitFor(() => expect(done).toHaveBeenCalled());
  expect(post.mock.calls[2][1]).toEqual(post.mock.calls[1][1]);
  expect(post.mock.calls[1][1]).toEqual({
    emails: ['alex'],
    patch: { total: 0 },
    until: 42,
    token: 'review',
  });
});
