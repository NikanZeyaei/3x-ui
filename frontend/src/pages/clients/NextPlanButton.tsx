import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarOutlined, ClockCircleOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Checkbox,
  Col,
  Flex,
  InputNumber,
  Modal,
  Popconfirm,
  Row,
  Spin,
  Tag,
  Typography,
  theme,
} from 'antd';

import { HttpUtil, SizeFormatter } from '@/utils';
import { keys } from '@/api/queryKeys';
import { getMessage } from '@/utils/messageBus';

const GiB = 1024 ** 3;
const endpoint = '/panel/api/clients/nextPlan';
interface Plan {
  id: string;
  days: number;
  bytes: number;
  carry: boolean;
  firstUse: boolean;
}
interface State {
  plan: Plan | null;
  clientId: number;
  total: number;
  used: number;
  expiry: number;
  enabled: boolean;
  recurring: boolean;
}

interface Props {
  email: string;
  zIndex: number;
  onActivated: () => void;
}

export default function NextPlanButton(props: Props) {
  const [open, setOpen] = useState(false);
  const { t } = useTranslation();
  const label = t('pages.clients.nextPlan.title', 'Next plan');
  return (
    <>
      <Button
        className="client-form-footer-extra"
        aria-label={label}
        title={label}
        icon={<CalendarOutlined aria-hidden />}
        onClick={() => setOpen(true)}
      >
        {label}
      </Button>
      {open && <NextPlanDialog {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

function NextPlanDialog({ email, zIndex, onActivated, onClose }: Props & { onClose: () => void }) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const cache = useQueryClient();
  const [volume, setVolume] = useState<number | null>(100);
  const [days, setDays] = useState<number | null>(30);
  const [carry, setCarry] = useState(false);
  const [firstUse, setFirstUse] = useState(false);
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const query = useQuery({
    queryKey: ['next-plan', email],
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: false,
    queryFn: async () => {
      const result = await HttpUtil.get<State>(endpoint, { email }, { silent: true });
      if (!result?.success || !result.obj)
        throw new Error(result?.msg || 'Failed to load next plan');
      return result.obj;
    },
  });
  const state = query.data;
  const plan = state?.plan;
  const remaining = state?.total ? Math.max(0, state.total - state.used) : 0;
  const editingPlan = editing || !plan;

  async function submit(action: 'queue' | 'activate' | 'cancel') {
    if (!state || busy) return;
    setBusy(true);
    setError('');
    try {
      const result = await HttpUtil.post<{ nodePending?: boolean }>(
        endpoint,
        {
          email,
          clientId: state.clientId,
          action,
          expectedId: plan?.id ?? '',
          ...(action === 'queue'
            ? { bytes: Math.round((volume ?? 0) * GiB), days, carry, firstUse }
            : {}),
        },
        { headers: { 'Content-Type': 'application/json' }, silent: true },
      );
      if (!result?.success) {
        setError(result?.msg || 'Unable to update next plan');
        setEditing(false);
        await query.refetch();
        return;
      }
      void cache.invalidateQueries({ queryKey: keys.clients.root() });
      getMessage().success(
        action === 'cancel'
          ? t('pages.clients.nextPlan.cancelled', 'Next plan cancelled')
          : action === 'activate'
            ? t('pages.clients.nextPlan.activated', 'Next plan activated')
            : t('pages.clients.nextPlan.queued', 'Next plan queued'),
      );
      if (result.obj?.nodePending) getMessage().warning(t('pages.nodes.configSyncPending'));
      if (action === 'activate') onActivated();
      else {
        setEditing(false);
        await query.refetch();
      }
    } catch {
      setError(t('somethingWentWrong'));
    } finally {
      setBusy(false);
    }
  }
  const size = (value: number) => SizeFormatter.sizeFormat(value);
  const expiry =
    state && state.expiry > 0
      ? new Date(state.expiry).toLocaleString()
      : state?.expiry
        ? t('pages.clients.nextPlan.first', 'Starts on first use')
        : t('pages.clients.nextPlan.unlimited', 'No expiry');
  const valid =
    !!days &&
    Number.isInteger(days) &&
    days > 0 &&
    days <= 36500 &&
    !!volume &&
    volume > 0 &&
    Number.isSafeInteger(Math.round(volume * GiB)) &&
    Math.round(volume * GiB) > 0;
  return (
    <Modal
      open
      zIndex={zIndex}
      width={516}
      title={
        <Flex gap={10} align="center">
          <CalendarOutlined aria-hidden />
          {t('pages.clients.nextPlan.title', 'Next plan')}
        </Flex>
      }
      onCancel={onClose}
      closable={!busy}
      mask={{ closable: !busy }}
      keyboard={!busy}
      footer={null}
    >
      {query.isPending ? (
        <Spin />
      ) : query.isError ? (
        <Alert type="error" title={query.error.message} />
      ) : (
        state && (
          <Flex vertical gap={16} style={{ marginTop: 16 }}>
            <Flex
              vertical
              gap={4}
              style={{
                padding: 14,
                borderRadius: token.borderRadiusLG,
                background: token.colorFillQuaternary,
              }}
            >
              <Flex justify="space-between" align="center" gap={8}>
                <Typography.Text strong ellipsis title={email}>
                  {email}
                </Typography.Text>
                <Tag color={state.enabled ? 'green' : 'default'}>
                  {state.enabled
                    ? t('pages.clients.nextPlan.current', 'Current plan')
                    : t('disabled')}
                </Tag>
              </Flex>
              <Typography.Text>
                {state.total
                  ? size(remaining) + ' ' + t('pages.clients.nextPlan.left', 'remaining')
                  : t('pages.clients.nextPlan.noLimit', 'Unlimited traffic')}{' '}
                · {expiry}
              </Typography.Text>
            </Flex>
            <Typography.Text type="secondary">
              {t(
                'pages.clients.nextPlan.backup',
                'Client exports omit queued plans. Use a full database backup to preserve them.',
              )}
            </Typography.Text>
            {!state.enabled && (
              <Alert
                type="warning"
                showIcon
                title={t(
                  'pages.clients.nextPlan.paused',
                  'Activation waits until this client is enabled.',
                )}
              />
            )}
            {plan && !editing ? (
              <>
                <Flex vertical gap={6}>
                  <Typography.Text type="secondary">
                    <ClockCircleOutlined aria-hidden />{' '}
                    {t('pages.clients.nextPlan.wait', 'Queued allowance')}
                  </Typography.Text>
                  <Typography.Title level={4} style={{ margin: 0 }}>
                    {plan.bytes ? (
                      <>
                        {size(plan.bytes)} · {plan.days} {t('pages.clients.nextPlan.days', 'days')}
                      </>
                    ) : (
                      t('somethingWentWrong')
                    )}
                  </Typography.Title>
                  <Typography.Text>
                    {plan.firstUse
                      ? t('pages.clients.nextPlan.first', 'Starts on first use')
                      : t('pages.clients.nextPlan.onActivation', 'Starts on activation')}{' '}
                    ·{' '}
                    {plan.carry
                      ? t('pages.clients.nextPlan.carry', 'Carry over unused traffic')
                      : t('pages.clients.nextPlan.noCarry', 'No carryover')}
                  </Typography.Text>
                </Flex>
              </>
            ) : (
              <>
                <Row gutter={12}>
                  <Col span={12}>
                    <Flex vertical gap={6}>
                      <label htmlFor="next-plan-volume">
                        {t('pages.clients.nextPlan.volume', 'New allowance (GB)')}
                      </label>
                      <InputNumber
                        id="next-plan-volume"
                        style={{ width: '100%' }}
                        value={volume}
                        min={1 / GiB}
                        max={Number.MAX_SAFE_INTEGER / GiB}
                        onChange={setVolume}
                      />
                    </Flex>
                  </Col>
                  <Col span={12}>
                    <Flex vertical gap={6}>
                      <label htmlFor="next-plan-days">
                        {t('pages.clients.nextPlan.duration', 'Duration (days)')}
                      </label>
                      <InputNumber
                        id="next-plan-days"
                        style={{ width: '100%' }}
                        value={days}
                        min={1}
                        max={36500}
                        precision={0}
                        onChange={setDays}
                      />
                    </Flex>
                  </Col>
                </Row>
                <Flex vertical gap={8}>
                  <Checkbox checked={carry} onChange={(e) => setCarry(e.target.checked)}>
                    {t('pages.clients.nextPlan.carry', 'Carry over unused traffic')}
                  </Checkbox>
                  <Checkbox checked={firstUse} onChange={(e) => setFirstUse(e.target.checked)}>
                    {t(
                      'pages.clients.nextPlan.firstUse',
                      'Start the clock on first use after activation',
                    )}
                  </Checkbox>
                </Flex>
              </>
            )}
            <Alert
              showIcon
              type="info"
              title={t(
                'pages.clients.nextPlan.explain',
                'Activates once when time or traffic runs out, whichever comes first.',
              )}
              description={
                state.recurring
                  ? t(
                      'pages.clients.nextPlan.precedence',
                      'The new plan replaces automatic renewal. Separate traffic resets stay in effect.',
                    )
                  : !state.total && !state.expiry
                    ? t(
                        'pages.clients.nextPlan.manual',
                        'This account has no limits. Use Activate now to start the plan.',
                      )
                    : undefined
              }
            />
            {error && <Alert type="error" title={error} />}
            <Flex gap={8} wrap justify="end">
              {editingPlan ? (
                <>
                  <Button disabled={busy} onClick={() => (editing ? setEditing(false) : onClose())}>
                    {t('cancel')}
                  </Button>
                  <Button
                    type="primary"
                    loading={busy}
                    disabled={!valid}
                    onClick={() => submit('queue')}
                  >
                    {plan
                      ? t('pages.clients.nextPlan.replace', 'Replace plan')
                      : t('pages.clients.nextPlan.queue', 'Queue plan')}
                  </Button>
                </>
              ) : (
                <>
                  <Popconfirm
                    zIndex={zIndex + 10}
                    title={t('pages.clients.nextPlan.remove', 'Remove the queued plan?')}
                    onConfirm={() => submit('cancel')}
                  >
                    <Button danger disabled={busy} style={{ marginInlineEnd: 'auto' }}>
                      {t('pages.clients.nextPlan.cancel', 'Cancel plan')}
                    </Button>
                  </Popconfirm>
                  <Button
                    disabled={busy || !plan.bytes}
                    onClick={() => {
                      setDays(plan.days);
                      setVolume(plan.bytes / GiB);
                      setCarry(plan.carry);
                      setFirstUse(plan.firstUse);
                      setEditing(true);
                    }}
                  >
                    {t('pages.clients.nextPlan.replaceAction', 'Replace')}
                  </Button>
                  <Popconfirm
                    zIndex={zIndex + 10}
                    title={t(
                      'pages.clients.nextPlan.confirm',
                      'End this period and start the queued plan?',
                    )}
                    description={t(
                      'pages.clients.nextPlan.confirmText',
                      'Current usage will be archived. The client editor will close without saving other edits.',
                    )}
                    onConfirm={() => submit('activate')}
                  >
                    <Button type="primary" disabled={!state.enabled || busy || !plan.bytes}>
                      {t('pages.clients.nextPlan.activate', 'Activate now')}
                    </Button>
                  </Popconfirm>
                </>
              )}
            </Flex>
          </Flex>
        )
      )}
    </Modal>
  );
}
