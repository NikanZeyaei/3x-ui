import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Spin,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { DeleteOutlined, PartitionOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { keys } from '@/api/queryKeys';
import { selectTagRender } from '@/components/form';
import { HttpUtil } from '@/utils';
import { formatInboundLabel } from '@/lib/inbounds/label';
import {
  BundleSchema,
  BundleListSchema,
  BundlePreviewSchema,
  BundleResultSchema,
  type InboundBundle,
  type BundlePreview,
} from '@/schemas/inboundBundle';

const base = '/panel/api/clients/inboundBundles';
const blank: InboundBundle = {
  id: 0,
  revision: '',
  name: '',
  paused: false,
  clientIds: [],
  inboundIds: [],
};

async function loadBundles() {
  const msg = await HttpUtil.get(base, undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg);
  return BundleListSchema.parse(msg.obj);
}

async function submitBundle(bundle: InboundBundle, remove: boolean, token?: string) {
  const msg = await HttpUtil.post(
    base + (token ? '/apply' : '/preview'),
    { bundle, delete: remove, token },
    { headers: { 'Content-Type': 'application/json' }, silent: true },
  );
  if (!msg.success) throw new Error(msg.msg);
  return token ? BundleResultSchema.parse(msg.obj) : BundlePreviewSchema.parse(msg.obj);
}

export default function InboundBundles() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button icon={<PartitionOutlined aria-hidden />} onClick={() => setOpen(true)}>
        {t('pages.groups.inboundBundles.title')}
      </Button>
      {open && <BundleManager onClose={() => setOpen(false)} />}
    </>
  );
}

function BundleManager({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const uid = useId();
  const [draft, setDraft] = useState<InboundBundle | null>(null);
  const [remove, setRemove] = useState(false);
  const [preview, setPreview] = useState<BundlePreview | null>(null);
  const [feedback, setFeedback] = useState<{
    type: 'success' | 'warning' | 'error';
    text: string;
  } | null>(null);
  const query = useQuery({
    queryKey: [...keys.clients.root(), 'inboundBundles'],
    queryFn: loadBundles,
    retry: false,
    gcTime: 0,
  });
  const data = query.data;
  const clients = useMemo(
    () =>
      data?.clients.map((c) => ({
        label: c.group ? c.email + ' · ' + c.group : c.email,
        value: c.id,
      })) ?? [],
    [data],
  );
  const groups = useMemo(
    () =>
      Array.from(new Set(data?.clients.map((c) => c.group).filter(Boolean)))
        .sort()
        .map((g) => ({ label: g, value: g })),
    [data],
  );
  const inbounds = useMemo(
    () =>
      data?.inbounds.map((i) => ({
        label: [
          formatInboundLabel(i.tag, i.remark),
          i.protocol.toUpperCase(),
          i.nodeId ? '#' + i.nodeId : '',
        ]
          .filter(Boolean)
          .join(' · '),
        value: i.id,
      })) ?? [],
    [data],
  );
  function edit(row: InboundBundle | null, deleting = false) {
    setPreview(null);
    setFeedback(null);
    setRemove(deleting);
    setDraft(row);
  }
  const action = useMutation({
    mutationFn: async () => submitBundle(BundleSchema.parse(draft), remove, preview?.token),
    onSuccess: (result) => {
      if ('token' in result) {
        setPreview(result);
        setFeedback(null);
        return;
      }
      edit(null);
      const pending =
        result.deferred || result.failed > 0 || result.nodePending || result.errors.length > 0;
      setFeedback({
        type: pending ? 'warning' : 'success',
        text: pending
          ? [t('pages.groups.inboundBundles.deferred'), ...result.errors].join(' ')
          : t('success'),
      });
      void queryClient.invalidateQueries({ queryKey: keys.clients.root() });
      void queryClient.invalidateQueries({ queryKey: keys.inbounds.root() });
    },
    onError: async (err) => {
      setPreview(null);
      setFeedback({ type: 'error', text: err.message || t('somethingWentWrong') });
      const latest = await query.refetch();
      if (
        draft?.id &&
        latest.data &&
        latest.data.bundles.find((b) => b.id === draft.id)?.revision !== draft.revision
      ) {
        setDraft(null);
        setRemove(false);
      }
    },
  });
  const locked = action.isPending;
  const canSubmit = !!draft && (remove || (!!draft.name.trim() && draft.inboundIds.length > 0));
  function cancel() {
    if (locked) return;
    if (preview) {
      setPreview(null);
      return;
    }
    if (draft) {
      edit(null);
      return;
    }
    onClose();
  }
  return (
    <Modal
      open
      width={660}
      title={
        <Space>
          <PartitionOutlined aria-hidden />
          {t('pages.groups.inboundBundles.title')}
        </Space>
      }
      onCancel={cancel}
      closable={!locked}
      footer={
        <Flex justify="end" gap={8}>
          <Button disabled={locked} onClick={cancel}>
            {t(draft ? 'cancel' : 'close')}
          </Button>
          {draft ? (
            <Button
              type="primary"
              danger={remove}
              disabled={!canSubmit}
              loading={locked}
              onClick={() => action.mutate()}
            >
              {preview ? t(remove ? 'delete' : 'save') : t('pages.groups.inboundBundles.preview')}
            </Button>
          ) : (
            <Button
              type="primary"
              icon={<PlusOutlined aria-hidden />}
              disabled={!data}
              onClick={() => edit(blank)}
            >
              {t('pages.groups.inboundBundles.new')}
            </Button>
          )}
        </Flex>
      }
    >
      <Flex vertical gap={14} style={{ paddingBlock: 12 }}>
        <Typography.Text type="secondary">{t('pages.groups.inboundBundles.help')}</Typography.Text>
        {query.isPending && <Spin />}
        {query.isError && (
          <Alert
            type="error"
            title={query.error.message}
            action={<Button onClick={() => query.refetch()}>{t('refresh')}</Button>}
          />
        )}
        {feedback && <Alert showIcon type={feedback.type} title={feedback.text} />}
        {!!data?.pending && (
          <Alert
            showIcon
            type="warning"
            title={t('pages.groups.inboundBundles.pending', { count: data.pending })}
          />
        )}
        {data &&
          !draft &&
          (data.bundles.length === 0 ? (
            <Typography.Text>{t('noData')}</Typography.Text>
          ) : (
            data.bundles.map((row) => (
              <Flex
                align="center"
                key={row.id}
                wrap
                gap={10}
                className="group-card"
                style={{ flexDirection: 'row' }}
              >
                <Flex vertical gap={4} style={{ flex: 1, minWidth: 130 }}>
                  <Typography.Text strong style={{ overflowWrap: 'anywhere' }}>
                    {row.name}
                  </Typography.Text>
                  <Typography.Text type="secondary">
                    {t('clients')} · {row.clientIds.length}　{t('menu.inbounds')} ·{' '}
                    {row.inboundIds.length}
                  </Typography.Text>
                </Flex>
                <Tag color={row.paused ? 'default' : 'green'}>
                  {t(row.paused ? 'disabled' : 'enabled')}
                </Tag>
                <Button onClick={() => edit(row)}>{t('edit')}</Button>
                <Button
                  danger
                  aria-label={t('removeItem', { item: row.name })}
                  icon={<DeleteOutlined aria-hidden />}
                  onClick={() => edit(row, true)}
                />
              </Flex>
            ))
          ))}
        {data &&
          draft &&
          (remove ? (
            <Typography.Title level={5}>
              {t('pages.groups.deleteConfirmTitle', { name: draft.name })}
            </Typography.Title>
          ) : (
            <Form layout="vertical" disabled={locked || !!preview} component="div">
              <Flex align="center" gap={18}>
                <Form.Item
                  htmlFor={uid + '-name'}
                  label={t('pages.groups.name')}
                  required
                  style={{ flex: 1, minWidth: 0 }}
                >
                  <Input
                    id={uid + '-name'}
                    maxLength={64}
                    value={draft.name}
                    onChange={(e) => edit({ ...draft, name: e.target.value })}
                  />
                </Form.Item>
                <Form.Item htmlFor={uid + '-active'} label={t('enabled')}>
                  <Switch
                    id={uid + '-active'}
                    checked={!draft.paused}
                    onChange={(on) => edit({ ...draft, paused: !on })}
                  />
                </Form.Item>
              </Flex>
              <Form.Item htmlFor={uid + '-inbounds'} label={t('menu.inbounds')} required>
                <Select
                  id={uid + '-inbounds'}
                  aria-label={t('menu.inbounds')}
                  mode="multiple"
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  tagRender={selectTagRender}
                  style={{ width: '100%', maxHeight: 128, overflowY: 'auto' }}
                  options={inbounds}
                  value={draft.inboundIds}
                  onChange={(inboundIds) => edit({ ...draft, inboundIds })}
                />
              </Form.Item>
              <Form.Item
                htmlFor={uid + '-clients'}
                label={t('clients') + ' · ' + draft.clientIds.length}
                style={{ marginBottom: 8 }}
              >
                <Select
                  id={uid + '-clients'}
                  aria-label={t('clients')}
                  mode="multiple"
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  tagRender={selectTagRender}
                  style={{ width: '100%', maxHeight: 128, overflowY: 'auto' }}
                  options={clients}
                  value={draft.clientIds}
                  onChange={(clientIds) => edit({ ...draft, clientIds })}
                />
              </Form.Item>
              {groups.length > 0 && (
                <Select
                  aria-label={t('pages.groups.inboundBundles.copyGroup')}
                  style={{ width: '100%' }}
                  placeholder={t('pages.groups.inboundBundles.copyGroup')}
                  value={null}
                  options={groups}
                  onChange={(group: string) => {
                    const ids = data.clients.filter((c) => c.group === group).map((c) => c.id);
                    edit({
                      ...draft,
                      clientIds: Array.from(new Set([...draft.clientIds, ...ids])),
                    });
                  }}
                />
              )}
            </Form>
          ))}
        {preview && (
          <Alert
            type={preview.detach ? 'warning' : 'info'}
            showIcon
            title={t('pages.groups.inboundBundles.impact', {
              attach: preview.attach,
              detach: preview.detach,
              affected: preview.affected,
            })}
            description={t('pages.groups.inboundBundles.preserve')}
          />
        )}
      </Flex>
    </Modal>
  );
}
