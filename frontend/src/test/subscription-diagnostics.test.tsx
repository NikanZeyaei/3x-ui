import { fireEvent, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import SubscriptionDiagnostics from '@/pages/clients/SubscriptionDiagnostics';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

const path = '/panel/api/clients/subscription/diagnostics';
const off = { until: 0, rows: null };

function openDiagnostics() {
  renderWithProviders(
    <SubscriptionDiagnostics id={42} inbounds={{ 1: { id: 1, remark: 'West' } }} />,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Subscription diagnostics' }));
}

describe('Subscription diagnostics', () => {
  it('previews an app without enabling history and explains excluded inbounds', async () => {
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(new Msg(true, '', { history: off }))
      .mockResolvedValueOnce(
        new Msg(true, '', {
          history: off,
          preview: {
            format: 'Base64',
            entries: 0,
            enabled: true,
            statusOnly: false,
            remoteSkipped: 0,
            slots: { active: true, registered: 2, limit: 2, full: true },
            rules: ['default'],
            inbounds: [{ id: 1, protocol: 'vless', reason: 'hosts', generated: 0 }],
          },
        }),
      );
    openDiagnostics();
    await screen.findByText('Record for 24 hours');
    fireEvent.click(screen.getByRole('button', { name: 'Run preview' }));
    expect(await screen.findByText('Host rules excluded all endpoints')).toBeTruthy();
    expect(screen.getByText('West')).toBeTruthy();
    expect(screen.getByText(/2 of 2 slots used/)).toBeTruthy();
    expect(post.mock.calls.map(([url, body]) => [url, body])).toEqual([
      [path, { id: 42, action: 'history' }],
      [path, { id: 42, action: 'preview', userAgent: 'v2rayNG/1.10' }],
    ]);
  });
  it('records only after opt-in and shows the refresh application and format', async () => {
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(new Msg(true, '', { history: off }))
      .mockResolvedValueOnce(
        new Msg(true, '', {
          history: {
            until: Date.now() + 60000,
            rows: [{ at: Date.now(), app: 'Mihomo', version: '1.19.2', format: 'Clash' }],
          },
        }),
      );
    openDiagnostics();
    fireEvent.click(await screen.findByText('Record for 24 hours'));
    expect(await screen.findByText('Mihomo 1.19.2')).toBeTruthy();
    expect(screen.getByText('Clash')).toBeTruthy();
    expect(post.mock.calls[1]?.[1]).toEqual({ id: 42, action: 'enable' });
  });
});
