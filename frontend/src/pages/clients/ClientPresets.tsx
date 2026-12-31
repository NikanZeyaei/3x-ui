import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Flex,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Typography,
  message,
} from 'antd';
import { DeleteOutlined, SaveOutlined } from '@ant-design/icons';
import { z } from 'zod';
import { HttpUtil } from '@/utils';
import { ClientBulkAddFormSchema } from '@/schemas/client';
import { delayedDaysFromExpiry, delayedExpiry } from '@/lib/clients/delayed-start';

const fields = ClientBulkAddFormSchema.pick({
  group: true,
  inboundIds: true,
  flow: true,
  totalGB: true,
  limitIp: true,
  limitHwid: true,
  reset: true,
  resetDay: true,
  resetWeekday: true,
  resetMax: true,
  trafficReset: true,
  trafficResetDay: true,
});
const presetSchema = z.object({
  id: z.number(),
  name: z.string(),
  policy: fields.extend({
    start: z.enum(['never', 'first', 'now', 'fixed']),
    days: z.number(),
    cutoff: z.number(),
    prefix: z.string(),
    suffix: z.string(),
  }),
});
type Policy = z.infer<typeof presetSchema>['policy'];
type Values = z.infer<typeof fields> & {
  expiryTime: number;
  emailMethod?: number;
  emailPrefix?: string;
  emailPostfix?: string;
};
const path = '/panel/api/clients/presets';
const DAY = 86400000;
export function presetExpiry(p: Policy, now: number) {
  switch (p.start) {
    case 'first':
      return delayedExpiry(p.days);
    case 'now':
      return now + Math.round(p.days * DAY);
    case 'fixed':
      return p.cutoff;
    default:
      return 0;
  }
}
export default function ClientPresets({
  read,
  apply,
  inbounds,
}: {
  read: () => Values;
  apply: (v: Values, prefix: string, suffix: string) => void;
  inbounds: { id: number }[];
}) {
  const { t } = useTranslation();
  const [msg, context] = message.useMessage();
  const [id, setId] = useState<number>();
  const [appliedExpiry, setAppliedExpiry] = useState<number>();
  const [rejected, setRejected] = useState<number>();
  const [draft, setDraft] = useState<z.infer<typeof presetSchema>>();
  const [busy, setBusy] = useState(false);
  const { data = [], refetch } = useQuery({
    queryKey: ['client-presets'],
    queryFn: async () => {
      const r = await HttpUtil.get(path);
      if (!r.success) throw new Error(r.msg);
      return presetSchema.array().parse(r.obj);
    },
    retry: false,
  });
  const current = data.find((p) => p.id === id);
  const stale = data.find((p) => p.id === rejected);
  function saveAs() {
    const v = read();
    const parsed = fields.safeParse(v);
    if (!parsed.success) {
      const issue = parsed.error.issues[0];
      msg.warning(
        issue.path[0] === 'inboundIds'
          ? t('pages.clients.selectInbound')
          : issue.path.join('.') + ' · ' + issue.message,
      );
      return;
    }
    const old = current?.policy;
    const start =
      v.expiryTime < 0
        ? 'first'
        : v.expiryTime > 0
          ? old?.start === 'now' && appliedExpiry === v.expiryTime
            ? 'now'
            : 'fixed'
          : 'never';
    setDraft({
      id: current?.id ?? 0,
      name: current?.name ?? '',
      policy: {
        ...parsed.data,
        start,
        cutoff: Math.max(0, v.expiryTime),
        days: v.expiryTime < 0 ? delayedDaysFromExpiry(v.expiryTime) : old?.days || 30,
        prefix:
          v.emailMethod === undefined
            ? (old?.prefix ?? '')
            : v.emailMethod > 0
              ? (v.emailPrefix ?? '')
              : '',
        suffix:
          v.emailMethod === undefined
            ? (old?.suffix ?? '')
            : v.emailMethod > 2
              ? (v.emailPostfix ?? '')
              : '',
      },
    });
  }
  async function submit(remove = false) {
    if (!remove && draft?.policy.start === 'fixed' && draft.policy.cutoff <= Date.now()) {
      msg.warning(t('clientPresets.stale'));
      return;
    }
    setBusy(true);
    try {
      const r = await HttpUtil.post(
        path + (remove ? '/delete' : ''),
        remove ? { id: rejected ?? id } : draft,
        {
          headers: { 'Content-Type': 'application/json' },
        },
      );
      if (!r.success) return;
      setRejected(undefined);
      setId(remove ? undefined : presetSchema.parse(r.obj).id);
      setDraft(undefined);
      await refetch();
    } catch {
      msg.error(t('somethingWentWrong'));
    } finally {
      setBusy(false);
    }
  }
  function edit(v: Partial<Policy>) {
    if (draft) setDraft({ ...draft, policy: { ...draft.policy, ...v } });
  }
  return (
    <>
      {context}
      <Flex wrap gap={8} align="center" style={{ marginBottom: 12 }}>
        <Select
          style={{ flex: '1 1 185px' }}
          aria-label={t('clientPresets.pick')}
          placeholder={t('clientPresets.pick')}
          allowClear
          value={current?.id}
          options={data.map((p) => ({ label: p.name, value: p.id }))}
          onChange={(key?: number) => {
            setRejected(undefined);
            const p = data.find((row) => row.id === key);
            if (!p) {
              setId(undefined);
              return;
            }
            if (
              p.policy.inboundIds.some((n) => !inbounds.some((i) => i.id === n)) ||
              (p.policy.start === 'fixed' && p.policy.cutoff <= Date.now())
            ) {
              setId(undefined);
              setRejected(key);
              return;
            }
            const expiryTime = presetExpiry(p.policy, Date.now());
            setAppliedExpiry(expiryTime);
            apply({ ...fields.parse(p.policy), expiryTime }, p.policy.prefix, p.policy.suffix);
            setId(key);
          }}
        />
        <Button icon={<SaveOutlined aria-hidden />} onClick={saveAs}>
          {current ? t('clientPresets.edit') : t('clientPresets.save')}
        </Button>
        {(current || stale) && (
          <Popconfirm title={t('clientPresets.remove')} onConfirm={() => submit(true)}>
            <Button danger icon={<DeleteOutlined aria-hidden />} aria-label={t('delete')} />
          </Popconfirm>
        )}
      </Flex>
      {stale && (
        <Alert
          type="warning"
          showIcon
          title={stale.name + ' · ' + t('clientPresets.stale')}
          action={
            <Button
              size="small"
              onClick={() => {
                const policy = stale.policy;
                const expiryTime = presetExpiry(policy, Date.now());
                const inboundIds = policy.inboundIds.filter((id) =>
                  inbounds.some((i) => i.id === id),
                );
                apply(
                  {
                    ...fields.parse(policy),
                    inboundIds,
                    expiryTime:
                      policy.start === 'fixed' && expiryTime <= Date.now() ? 0 : expiryTime,
                  },
                  policy.prefix,
                  policy.suffix,
                );
                setRejected(undefined);
                setId(stale.id);
                setAppliedExpiry(expiryTime);
              }}
            >
              {t('clientPresets.edit')}
            </Button>
          }
          closable
          onClose={() => setRejected(undefined)}
        />
      )}
      {draft && (
        <Modal
          open
          title={t('clientPresets.save')}
          width={445}
          confirmLoading={busy}
          onCancel={() => setDraft(undefined)}
          okText={draft.id && draft.name.trim() === current?.name ? t('update') : t('save')}
          okButtonProps={{
            disabled:
              !draft.name.trim() ||
              (['now', 'first'].includes(draft.policy.start) && !draft.policy.days),
          }}
          onOk={() => submit()}
        >
          <Flex vertical gap={14}>
            <Input
              autoFocus
              aria-label={t('clientPresets.name')}
              placeholder={t('clientPresets.name')}
              value={draft.name}
              maxLength={64}
              onChange={(e) =>
                setDraft({
                  ...draft,
                  name: e.target.value,
                  id: e.target.value.trim() === current?.name ? current.id : 0,
                })
              }
            />
            <Flex gap={8}>
              <Select
                style={{ flex: 1 }}
                aria-label={t('pages.clients.delayedStart')}
                value={draft.policy.start}
                onChange={(start) => edit({ start })}
                options={['never', 'now', 'first', ...(draft.policy.cutoff ? ['fixed'] : [])].map(
                  (key) => ({
                    value: key,
                    label: {
                      never: t('clientPresets.never'),
                      now: t('clientPresets.now'),
                      first: t('clientPresets.first'),
                      fixed: t('clientPresets.fixed'),
                    }[key],
                  }),
                )}
              />
              {['now', 'first'].includes(draft.policy.start) && (
                <InputNumber
                  aria-label={t('clientPresets.days')}
                  min={0.00001}
                  max={36500}
                  value={draft.policy.days}
                  onChange={(days) => edit({ days: days ?? 0 })}
                  suffix={t('clientPresets.days')}
                  style={{ width: 130 }}
                />
              )}
            </Flex>
            <Flex gap={8}>
              <Input
                maxLength={Math.max(0, 96 - draft.policy.suffix.length)}
                value={draft.policy.prefix}
                aria-label={t('pages.clients.prefix')}
                placeholder={t('pages.clients.prefix')}
                onChange={(e) => edit({ prefix: e.target.value })}
              />
              <Input
                maxLength={Math.max(0, 96 - draft.policy.prefix.length)}
                value={draft.policy.suffix}
                aria-label={t('pages.clients.postfix')}
                placeholder={t('pages.clients.postfix')}
                onChange={(e) => edit({ suffix: e.target.value })}
              />
            </Flex>
            <Typography.Text type="secondary">{t('clientPresets.note')}</Typography.Text>
          </Flex>
        </Modal>
      )}
    </>
  );
}
