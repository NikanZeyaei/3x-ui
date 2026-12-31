import { useEffect, useRef, useState } from 'react';
import {
  Alert,
  Button,
  Empty,
  Flex,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { ExperimentOutlined, HistoryOutlined, ReloadOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';
import type { InboundOption } from '@/hooks/useClients';
import { HttpUtil } from '@/utils';

interface Refresh {
  at: number;
  app: string;
  version: string;
  format: string;
}
interface Decision {
  id: number;
  protocol: string;
  reason: string;
  generated: number;
  nodeWarning?: string;
}
interface Diagnostics {
  history: { until: number; rows: Refresh[] | null };
  preview?: {
    format: string;
    enabled: boolean;
    entries: number;
    statusOnly: boolean;
    remoteSkipped: number;
    entriesUnknown?: boolean;
    slots: { active: boolean; registered: number; limit: number; full: boolean };
    rules: string[];
    inbounds: Decision[];
  };
}
type Action = 'history' | 'enable' | 'disable' | 'clear' | 'preview';
const apps = [
  'v2rayNG/1.10',
  'Happ/4.0',
  'Mihomo/1.19',
  'ClashMeta/1.19',
  'Shadowrocket/2.2',
  'Loon/3.2',
  'Incy/1.0',
  'sing-box/1.12',
];
export default function SubscriptionDiagnostics({
  id,
  inbounds,
}: {
  id: number;
  inbounds: Record<number, InboundOption>;
}) {
  const { t } = useTranslation();
  const reasons: Record<string, string> = {
    hosts: t('subscriptionDiagnostics.hosts'),
    clientDisabled: t('disabled'),
    disabled: t('subscriptionDiagnostics.disabled'),
    hidden: t('subscriptionDiagnostics.hidden'),
    unsupported: t('subscriptionDiagnostics.unsupported'),
  };
  const nodeWarnings: Record<string, string> = {
    disabled: t('subscriptionDiagnostics.nodeDisabled'),
    offline: t('subscriptionDiagnostics.offline'),
    unknown: t('subscriptionDiagnostics.unknown'),
    core: t('subscriptionDiagnostics.core'),
  };
  const rules: Record<string, string> = {
    clash: t('subscriptionDiagnostics.clash'),
    json: t('subscriptionDiagnostics.json'),
    default: t('subscriptionDiagnostics.default'),
    loon: t('subscriptionDiagnostics.loon'),
  };

  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<Action>();
  const [error, setError] = useState('');
  const [history, setHistory] = useState<Diagnostics['history']>();
  const [preview, setPreview] = useState<Diagnostics['preview']>();
  const [app, setApp] = useState(apps[0]);
  const [custom, setCustom] = useState('');
  const userAgent = app === 'custom' ? custom.trim() : app;
  const current = useRef(0);
  const enabled = !!history?.until;
  useEffect(() => {
    if (!history?.until) return;
    const timer = window.setTimeout(
      () => setHistory({ until: 0, rows: null }),
      Math.max(0, history.until - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [history?.until]);

  async function request(action: Action) {
    const generation = ++current.current;
    setBusy(action);
    setError('');
    if (action === 'preview') setPreview(undefined);
    try {
      const response = await HttpUtil.post<Diagnostics>(
        '/panel/api/clients/subscription/diagnostics',
        {
          id,
          action,
          ...(action === 'preview' ? { userAgent } : {}),
        },
        { silent: true },
      );
      if (generation !== current.current) return;
      if (!response.success || !response.obj) {
        setError(response.msg || t('somethingWentWrong'));
        return;
      }
      setHistory(response.obj.history);
      if (action === 'preview') setPreview(response.obj.preview);
    } catch {
      if (generation === current.current) setError(t('somethingWentWrong'));
    } finally {
      if (generation === current.current) setBusy(undefined);
    }
  }

  return (
    <>
      <Button
        style={{ alignSelf: 'flex-start' }}
        size="small"
        icon={<ExperimentOutlined aria-hidden />}
        onClick={() => {
          setOpen(true);
          void request('history');
        }}
      >
        {t('subscriptionDiagnostics.title')}
      </Button>
      <Modal
        open={open}
        width={690}
        title={t('subscriptionDiagnostics.title')}
        footer={null}
        onCancel={() => {
          current.current++;
          setOpen(false);
          setHistory(undefined);
          setPreview(undefined);
          setError('');
          setBusy(undefined);
        }}
      >
        <Flex vertical gap={14}>
          {error && <Alert type="error" showIcon title={error} />}
          <Flex vertical gap={8}>
            <Typography.Text strong>{t('subscriptionDiagnostics.test')}</Typography.Text>
            <Flex gap={8} wrap>
              <Select
                aria-label={t('subscriptionDiagnostics.app')}
                style={{ flex: '1 1 170px' }}
                value={app}
                onChange={(v) => {
                  setApp(v);
                  setPreview(undefined);
                }}
                disabled={!!busy}
                options={[
                  ...apps.map((value) => ({ value, label: value.replace('/', ' ') })),
                  { value: 'custom', label: t('subscriptionDiagnostics.custom') },
                ]}
              />
              {app === 'custom' && (
                <Input
                  aria-label="User-Agent"
                  placeholder={t('subscriptionDiagnostics.placeholder')}
                  style={{ flex: '1 1 175px' }}
                  disabled={!!busy}
                  maxLength={256}
                  value={custom}
                  onChange={(e) => {
                    setCustom(e.target.value);
                    setPreview(undefined);
                  }}
                />
              )}
              <Button
                type="primary"
                loading={busy === 'preview'}
                disabled={!userAgent || !!busy}
                onClick={() => void request('preview')}
              >
                {t('subscriptionDiagnostics.run')}
              </Button>
            </Flex>
            <Typography.Text type="secondary">{t('subscriptionDiagnostics.help')}</Typography.Text>
          </Flex>
          {preview && (
            <>
              <Flex gap={8} wrap align="center" role="status">
                <Tag color={preview.entries ? 'blue' : 'orange'}>{preview.format}</Tag>
                <Typography.Text strong>
                  {preview.entriesUnknown
                    ? t('subscriptionDiagnostics.multiple', { n: '?' })
                    : preview.entries === 1
                      ? t('subscriptionDiagnostics.single', { n: preview.entries })
                      : t('subscriptionDiagnostics.multiple', { n: preview.entries })}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {preview.rules.map((rule) => rules[rule]).join(' → ')}
                </Typography.Text>
              </Flex>
              {/^sing-box($|[/ ])/i.test(userAgent) && (
                <Alert showIcon type="warning" title={t('subscriptionDiagnostics.singBox')} />
              )}
              {!preview.enabled && (
                <Alert showIcon type="warning" title={t('subscriptionDiagnostics.noClient')} />
              )}
              {preview.statusOnly && (
                <Alert showIcon type="warning" title={t('subscriptionDiagnostics.status')} />
              )}
              {!!preview.remoteSkipped && (
                <Alert showIcon type="info" title={t('subscriptionDiagnostics.remote')} />
              )}
              <Table<Decision>
                size="small"
                rowKey="id"
                dataSource={preview.inbounds}
                pagination={
                  preview.inbounds.length > 5 ? { pageSize: 5, showSizeChanger: false } : false
                }
                locale={{ emptyText: t('subscriptionDiagnostics.empty') }}
                columns={[
                  {
                    title: t('subscriptionDiagnostics.inbound'),
                    render: (_, r) => (
                      <span style={{ overflowWrap: 'anywhere' }}>
                        {inbounds[r.id]?.remark || inbounds[r.id]?.tag || '#' + r.id}
                        {r.nodeWarning && <Tag color="orange">{nodeWarnings[r.nodeWarning]}</Tag>}
                      </span>
                    ),
                  },
                  { title: t('subscriptionDiagnostics.protocol'), dataIndex: 'protocol' },
                  {
                    title: preview.statusOnly
                      ? t('subscriptionDiagnostics.before')
                      : t('subscriptionDiagnostics.result'),
                    render: (_, r) =>
                      r.generated ? (
                        <Tag color="green">
                          {t('subscriptionDiagnostics.rendered', { n: r.generated })}
                        </Tag>
                      ) : (
                        reasons[r.reason]
                      ),
                  },
                ]}
              />
              <Typography.Text type="secondary">
                {!preview.enabled
                  ? t('subscriptionDiagnostics.noDevice')
                  : preview.slots.active
                    ? `${t('subscriptionDiagnostics.slots', { used: preview.slots.registered, limit: preview.slots.limit })} ${preview.slots.full ? t('subscriptionDiagnostics.full') : ''}`
                    : t('subscriptionDiagnostics.unlimited')}{' '}
                {t('subscriptionDiagnostics.eligible')}
              </Typography.Text>
            </>
          )}
          <Flex justify="space-between" align="center" gap={8} wrap>
            <Space>
              <HistoryOutlined aria-hidden />
              <Typography.Text strong>{t('subscriptionDiagnostics.history')}</Typography.Text>
              <Button
                icon={<ReloadOutlined aria-hidden />}
                aria-label={t('subscriptionDiagnostics.history')}
                type="text"
                size="small"
                loading={busy === 'history'}
                disabled={!!busy}
                onClick={() => void request('history')}
              />
            </Space>
            {history && (
              <Space wrap>
                {enabled && !!history.rows?.length && (
                  <Popconfirm
                    title={t('subscriptionDiagnostics.askClear')}
                    onConfirm={() => request('clear')}
                  >
                    <Button size="small" disabled={!!busy}>
                      {t('subscriptionDiagnostics.clear')}
                    </Button>
                  </Popconfirm>
                )}
                {enabled ? (
                  <Popconfirm
                    title={t('subscriptionDiagnostics.askStop')}
                    onConfirm={() => request('disable')}
                  >
                    <Button size="small" danger disabled={!!busy}>
                      {t('subscriptionDiagnostics.stop')}
                    </Button>
                  </Popconfirm>
                ) : (
                  <Button
                    size="small"
                    loading={busy === 'enable'}
                    disabled={!!busy}
                    onClick={() => void request('enable')}
                  >
                    {t('subscriptionDiagnostics.record')}
                  </Button>
                )}
              </Space>
            )}
          </Flex>
          <Typography.Text type="secondary">
            {enabled && (
              <Tag color="green">
                {t('subscriptionDiagnostics.until', {
                  date: new Date(history.until).toLocaleString(),
                })}
              </Tag>
            )}
            {t('subscriptionDiagnostics.retention')}
          </Typography.Text>
          {history &&
            enabled &&
            (history.rows?.length ? (
              <Table<Refresh & { index: number }>
                size="small"
                rowKey="index"
                dataSource={history.rows.map((row, index) => ({ ...row, index })).reverse()}
                pagination={
                  history.rows.length > 5 ? { pageSize: 5, showSizeChanger: false } : false
                }
                columns={[
                  {
                    title: t('subscriptionDiagnostics.time'),
                    render: (_, r) => new Date(r.at).toLocaleString(),
                  },
                  {
                    title: t('subscriptionDiagnostics.application'),
                    render: (_, r) => [r.app, r.version].filter(Boolean).join(' '),
                  },
                  {
                    title: t('subscriptionDiagnostics.format'),
                    render: (_, r) => <Tag>{r.format}</Tag>,
                  },
                ]}
              />
            ) : (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={t('subscriptionDiagnostics.waiting')}
              />
            ))}
        </Flex>
      </Modal>
    </>
  );
}
