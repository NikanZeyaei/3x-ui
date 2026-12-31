import { useState } from 'react';
import {
  Alert,
  Button,
  Flex,
  Input,
  InputNumber,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { HttpUtil } from '@/utils';
import type { GroupBulkScope } from '@/api/groupClients';

const GiB = 1073741824;
const values = z.object({
  enabled: z.boolean().optional(),
  resetMax: z.number().optional(),
  total: z.number(),
  expiry: z.number(),
  devices: z.number(),
  group: z.string(),
  interval: z.number(),
  day: z.number(),
  weekday: z.number(),
});
const schema = z.object({
  token: z.string(),
  until: z.number(),
  nodePending: z.boolean().optional(),
  nodeResults: z.array(z.object({ status: z.string() })).optional(),
  rows: z.array(
    z.object({
      email: z.string(),
      before: values,
      after: values,
      status: z.string(),
      reason: z.string().optional(),
      queuedPlan: z.boolean().optional(),
    }),
  ),
});
type Result = z.infer<typeof schema>;
type Mode = 'keep' | 'add' | 'set' | 'clear';
export type ReviewTarget = { emails: string[] } | GroupBulkScope;
export default function BulkReview({
  target,
  onBusy,
  done,
  close,
}: {
  target: ReviewTarget;
  onBusy?: (busy: boolean) => void;
  done: () => void;
  close: () => void;
}) {
  const { t } = useTranslation();
  const label = (k: string) => t('bulkReview.labels.' + k);
  const [mode, setMode] = useState<Record<string, Mode>>({});
  const [input, setInput] = useState<Record<string, number | string>>({});
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<Result>();
  const [complete, setComplete] = useState(false);
  const [error, setError] = useState(false);
  const fields = ['total', 'expiry', 'devices', 'group', 'renewal'];
  const patch: Record<string, number | string> = {};
  let valid = true;
  for (const key of fields) {
    const m = mode[key];
    if (!m || m === 'keep') continue;
    if (m === 'clear') {
      patch[key] = key === 'group' ? '' : 0;
      continue;
    }
    const v = input[key];
    if (key === 'group') {
      patch.group = String(v ?? '').trim();
      if (!patch.group || new TextEncoder().encode(patch.group).length > 128) valid = false;
      continue;
    }
    const n = key === 'expiry' && m === 'set' ? new Date(String(v)).getTime() : Number(v);
    const amount = key === 'total' ? Math.round(n * GiB) : n;
    if (!Number.isSafeInteger(amount) || !amount || (m === 'set' && amount < 0)) valid = false;
    patch[m === 'add' ? (key === 'total' ? 'addBytes' : 'addDays') : key] = amount;
  }
  const rows = preview?.rows ?? [];
  const changed = rows.filter((row) => row.status === 'change').length;
  async function run() {
    setBusy(true);
    onBusy?.(true);
    setError(false);
    try {
      const send = () =>
        HttpUtil.post(
          '/panel/api/clients/bulkReview',
          { ...target, patch, token: preview?.token, until: preview?.until },
          { headers: { 'Content-Type': 'application/json' } },
        );
      let result = await send();
      while (
        preview &&
        result.success &&
        z.object({ pending: z.literal(true) }).safeParse(result.obj).success
      ) {
        result = await send();
      }
      if (!result.success) {
        // Keep the signed confirmation available after a dropped response.
        // Reusing it retrieves the same job instead of applying an additive edit twice.
        setError(true);
        return;
      }
      const data = schema.parse(result.obj);
      if (preview) {
        setComplete(true);
        done();
      }
      setPreview(data);
    } catch {
      setError(true);
    } finally {
      setBusy(false);
      onBusy?.(false);
    }
  }
  function format(k: string, v: z.infer<typeof values>) {
    switch (k) {
      case 'enabled':
        return t(v.enabled ? 'enabled' : 'disabled');
      case 'resetMax':
        return String(v.resetMax || '∞');
      case 'total':
        return v.total ? v.total / GiB + ' GB' : '∞';
      case 'expiry':
        return v.expiry < 0
          ? Number((-v.expiry / 86400000).toFixed(8)) +
              'd (' +
              t('pages.clients.delayedStart') +
              ')'
          : v.expiry
            ? new Date(v.expiry).toLocaleString()
            : '∞';
      case 'devices':
        return String(v.devices || '∞');
      case 'group':
        return v.group || '—';
      default:
        return v.day
          ? label('monthly') + ' ' + v.day
          : v.weekday
            ? label('weekly') + ' ' + v.weekday
            : v.interval
              ? v.interval + 'd'
              : '—';
    }
  }
  const diff = (r: Result['rows'][number]) =>
    [...fields, 'enabled', 'resetMax']
      .filter((k) => format(k, r.before) !== format(k, r.after))
      .map(
        (k) =>
          (k === 'enabled'
            ? t('status')
            : k === 'resetMax'
              ? t('pages.clients.renewMax')
              : label(k)) +
          ' · ' +
          format(k, r.before) +
          ' → ' +
          format(k, r.after),
      );
  function download() {
    const blob = new Blob([JSON.stringify(rows, null, 2)], { type: 'application/json' });
    const link = document.createElement('a');
    link.href = URL.createObjectURL(blob);
    link.download = 'client-review.json';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
  }
  return (
    <Flex vertical gap={14}>
      {error && <Alert type="warning" showIcon title={label('retry')} />}
      {!preview ? (
        <>
          <Typography.Text type="secondary">{label('hint')}</Typography.Text>
          {fields.map((k) => {
            const m = mode[k] ?? 'keep';
            const opts = [
              'keep',
              'set',
              ...(['expiry', 'total'].includes(k) ? ['add'] : []),
              'clear',
            ];
            return (
              <Flex key={k} gap={8} align="center" wrap>
                <Typography.Text style={{ flex: '1 1 145px' }}>{label(k)}</Typography.Text>
                <Select
                  aria-label={label(k)}
                  value={m}
                  disabled={busy}
                  style={{ width: 140 }}
                  options={opts.map((v) => ({ value: v, label: label(v) }))}
                  onChange={(v) => {
                    setMode({ ...mode, [k]: v });
                    setInput({ ...input, [k]: '' });
                  }}
                />
                <div style={{ flex: '1 1 180px' }}>
                  {m === 'clear' ? (
                    <Tag color="orange">
                      {k === 'total' || k === 'devices' || k === 'expiry'
                        ? t('unlimited')
                        : t('clear')}
                    </Tag>
                  ) : m === 'keep' ? null : k === 'group' || (k === 'expiry' && m === 'set') ? (
                    <Input
                      aria-label={label(k)}
                      maxLength={k === 'group' ? 128 : undefined}
                      type={k === 'group' ? 'text' : 'datetime-local'}
                      disabled={busy}
                      value={String(input[k] ?? '')}
                      onChange={(e) => setInput({ ...input, [k]: e.target.value })}
                    />
                  ) : (
                    <InputNumber
                      aria-label={label(k)}
                      style={{ width: '100%' }}
                      disabled={busy}
                      min={
                        m === 'add'
                          ? k === 'total'
                            ? -8388607
                            : -36500
                          : k === 'total'
                            ? 0.001
                            : 1
                      }
                      max={k === 'total' ? 8388607 : k === 'devices' ? 1000000 : 36500}
                      precision={k === 'total' ? 3 : 0}
                      suffix={k === 'total' ? 'GB' : k === 'devices' ? undefined : label('days')}
                      value={typeof input[k] === 'number' ? input[k] : null}
                      onChange={(v) => setInput({ ...input, [k]: v ?? '' })}
                    />
                  )}
                </div>
              </Flex>
            );
          })}
        </>
      ) : (
        <>
          <Space wrap>
            {Array.from(new Set(rows.map((r) => r.status))).map((s) => (
              <Tag
                color={
                  s === 'change'
                    ? 'blue'
                    : s === 'applied'
                      ? 'green'
                      : s === 'unchanged'
                        ? 'default'
                        : 'orange'
                }
                key={s}
              >
                {rows.filter((r) => r.status === s).length} · {label(s)}
              </Tag>
            ))}
          </Space>
          {(preview.nodePending || preview.nodeResults?.some((r) => r.status !== 'applied')) && (
            <Alert type="warning" title={label('pending')} />
          )}
          <Table
            key={complete ? 'results' : 'preview'}
            size="small"
            rowKey="email"
            pagination={{ pageSize: 6, showSizeChanger: false }}
            dataSource={rows}
            scroll={{ x: 510 }}
            columns={[
              { title: t('pages.clients.email'), dataIndex: 'email', width: 140, ellipsis: true },
              {
                title: label('changes'),
                render: (_, r) => (
                  <>
                    {diff(r).map((x) => (
                      <div key={x}>{x}</div>
                    ))}
                    {r.queuedPlan && (
                      <Typography.Text type="warning">{label('queuedPlan')}</Typography.Text>
                    )}
                  </>
                ),
              },
              {
                title: t('status'),
                dataIndex: 'status',
                width: 142,
                render: (s: string, row) =>
                  row.reason
                    ? label(s) +
                      ' · ' +
                      (row.reason === 'usage' ? t('pages.clients.usageHistory') : t('update'))
                    : label(s),
                filters: [...new Set(rows.map((r) => r.status))].map((s) => ({
                  text: label(s),
                  value: s,
                })),
                onFilter: (s, r) => s === r.status,
              },
            ]}
          />
        </>
      )}
      <Flex gap={8} justify="end" wrap>
        {preview && <Button onClick={download}>{t('download')}</Button>}
        {preview && !complete && (
          <Button disabled={busy} onClick={() => setPreview(undefined)}>
            {label('back')}
          </Button>
        )}
        {complete ? (
          <Button type="primary" onClick={close}>
            {t('close')}
          </Button>
        ) : (
          <Button
            type="primary"
            loading={busy}
            disabled={!valid || !Object.keys(patch).length || (!!preview && !changed)}
            onClick={run}
          >
            {preview ? label('apply') + ' (' + changed + ')' : label('preview')}
          </Button>
        )}
      </Flex>
    </Flex>
  );
}
