// Admin Payments page (feature-14): payment channels and payment intents.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { displayCurrencyLabel, formatMoney } from '../display';
import { formatTime, type PageMeta } from '../api';
import { Dialog, ErrorBanner, Pagination, RowActionsMenu, Toast } from '../components';

const PAGE_SIZE = 20;

interface PaymentChannel {
  channelId: string;
  type: string;
  displayName: string;
  enabled: boolean;
  createdAt: string;
  webhookPath: string;
}

interface PaymentIntent {
  intentId: string;
  accountId: string;
  amountCents: string;
  channel: string;
  status: string;
  idempotencyKey: string;
  reference: string;
  createdAt: string;
  paidAt: string;
  payUrl: string;
}

export default function BillingPaymentsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const [channels, setChannels] = useState<PaymentChannel[]>([]);
  const [intents, setIntents] = useState<PaymentIntent[]>([]);
  const [intentTotal, setIntentTotal] = useState(0);
  const [intentOffset, setIntentOffset] = useState(0);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [channelDialogOpen, setChannelDialogOpen] = useState(false);
  const [intentDialogOpen, setIntentDialogOpen] = useState(false);

  const loadChannels = useCallback(async () => {
    try {
      const data = await api.get<{ channels?: PaymentChannel[] }>(
        '/api/v1/admin/billing/payment-channels?page.limit=100',
        orgId,
      );
      setChannels(data.channels || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('payments.loadFailed'));
    }
  }, [api, orgId, t]);

  useEffect(() => {
    void loadChannels();
  }, [loadChannels]);

  useEffect(() => {
    const params = new URLSearchParams({
      'page.offset': String(intentOffset),
      'page.limit': String(PAGE_SIZE),
    });
    api
      .get<{ intents?: PaymentIntent[]; pageMeta?: PageMeta }>(
        `/api/v1/admin/billing/payment-intents?${params.toString()}`,
        orgId,
      )
      .then((data) => {
        setIntents(data.intents || []);
        setIntentTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
      })
      .catch((e) => setError(e instanceof Error ? e.message : t('payments.intentsLoadFailed')));
  }, [api, orgId, intentOffset, t]);

  // A different organization is a different ledger: start at its first page.
  useEffect(() => {
    setIntentOffset(0);
  }, [orgId]);

  const payIntent = async (intentId: string) => {
    setError('');
    try {
      await api.post(`/api/v1/admin/billing/payment-intents/${intentId}:pay`, orgId, {});
      setIntents((prev) =>
        prev.map((i) => (i.intentId === intentId ? { ...i, status: 'paid' } : i)),
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : t('payments.paymentFailed'));
    }
  };

  const retryCheckout = async (intent: PaymentIntent) => {
    setError('');
    try {
      await api.post('/api/v1/admin/billing/payment-intents', orgId, {
        accountId: intent.accountId,
        amountCents: intent.amountCents,
        channel: intent.channel,
        idempotencyKey: intent.idempotencyKey,
        reference: intent.reference,
      });
      setNotice(t('payments.retrySuccess', { id: intent.intentId }));
      void api
        .get<{ intents?: PaymentIntent[]; pageMeta?: PageMeta }>(
          `/api/v1/admin/billing/payment-intents?page.offset=${intentOffset}&page.limit=${PAGE_SIZE}`,
          orgId,
        )
        .then((data) => {
          setIntents(data.intents || []);
          setIntentTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
        })
        .catch(() => {});
    } catch (e) {
      setError(e instanceof Error ? e.message : t('payments.createIntentFailed'));
    }
  };

  const toggleChannel = async (channel: PaymentChannel, enable: boolean) => {
    setError('');
    try {
      await api.post(
        `/api/v1/admin/billing/payment-channels/${channel.channelId}:${enable ? 'enable' : 'disable'}`,
        orgId,
        {},
      );
      setNotice(
        t(enable ? 'payments.enableSuccess' : 'payments.disableSuccess', {
          name: channel.displayName || channel.channelId,
        }),
      );
      await loadChannels();
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : t(enable ? 'payments.enableFailed' : 'payments.disableFailed'),
      );
    }
  };

  return (
    <div className="page">
      <div className="page-header">
        <h1>{t('payments.title')}</h1>
        <button
          className="primary"
          data-testid="payment-channel-create-open"
          onClick={() => {
            setError('');
            setChannelDialogOpen(true);
          }}
        >
          {t('payments.createChannel')}
        </button>
      </div>
      <Toast message={notice} onDismiss={() => setNotice('')} testId="payments-toast" />
      {error && <ErrorBanner message={error} />}
      <h2>{t('payments.channels')}</h2>
      <table className="table" data-testid="payments-table">
        <thead>
          <tr>
            <th>{t('payments.colChannel')}</th>
            <th>{t('payments.colType')}</th>
            <th>{t('payments.colStatus')}</th>
            <th className="col-actions">{t('common.actions')}</th>
          </tr>
        </thead>
        <tbody>
          {channels.map((c) => (
            <tr key={c.channelId} data-testid={`payment-channel-row-${c.channelId}`}>
              <td>
                {c.displayName}
                <div className="muted small mono">{c.channelId}</div>
                {c.webhookPath && (
                  <div
                    className="muted small mono"
                    data-testid={`payment-channel-webhook-${c.channelId}`}
                  >
                    {c.webhookPath}
                  </div>
                )}
              </td>
              <td>{tEnum('state', c.type)}</td>
              <td>{c.enabled ? t('common.enabled') : t('common.disabled')}</td>
              <td>
                <RowActionsMenu
                  label={t('common.actionsFor', { name: c.displayName || c.channelId })}
                  testId={`payment-channel-actions-${c.channelId}`}
                  actions={[
                    {
                      key: `payment-channel-${c.enabled ? 'disable' : 'enable'}-${c.channelId}`,
                      label: t(c.enabled ? 'payments.disableChannel' : 'payments.enableChannel'),
                      danger: c.enabled,
                      onClick: () => void toggleChannel(c, !c.enabled),
                    },
                  ]}
                />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="page-header">
        <h2>{t('payments.intents')}</h2>
        <button
          className="secondary"
          data-testid="payment-intent-create-open"
          onClick={() => {
            setError('');
            setIntentDialogOpen(true);
          }}
        >
          {t('payments.createIntent')}
        </button>
      </div>
      {intents.length === 0 ? (
        <div className="empty">{t('payments.intentsEmpty')}</div>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>{t('payments.colAmount')}</th>
              <th>{t('payments.colChannel')}</th>
              <th>{t('payments.colStatus')}</th>
              <th>{t('payments.colCreated')}</th>
              <th>{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {intents.map((i) => (
              <tr key={i.intentId} data-testid={`payment-intent-row-${i.intentId}`}>
                <td>{formatMoney(i.amountCents)}</td>
                <td>{i.channel}</td>
                <td data-testid={`payment-intent-status-${i.intentId}`}>{tEnum('state', i.status)}</td>
                <td>{formatTime(i.createdAt)}</td>
                <td>
                  {i.status === 'pending' &&
                    (channels.find((c) => c.channelId === i.channel)?.type === 'mock' ||
                      (i.payUrl || '').startsWith('/api/v1/admin/billing/payment-intents/')) && (
                      <button
                        data-testid={`payment-intent-pay-${i.intentId}`}
                        onClick={() => void payIntent(i.intentId)}
                      >
                        {t('payments.simulate')}
                      </button>
                    )}
                  {i.status === 'pending' &&
                    i.payUrl &&
                    !i.payUrl.startsWith('/api/v1/admin/billing/payment-intents/') && (
                      <button
                        type="button"
                        data-testid={`payment-intent-pay-${i.intentId}`}
                        onClick={() => window.open(i.payUrl, '_blank', 'noopener,noreferrer')}
                      >
                        {t('payments.openCheckout')}
                      </button>
                    )}
                  {i.status === 'pending' &&
                    !i.payUrl &&
                    channels.find((c) => c.channelId === i.channel)?.type === 'stripe' && (
                      <button
                        data-testid={`payment-intent-pay-${i.intentId}`}
                        onClick={() => void retryCheckout(i)}
                      >
                        {t('payments.retryCheckout')}
                      </button>
                    )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {intentTotal > PAGE_SIZE && (
        <Pagination
          offset={intentOffset}
          limit={PAGE_SIZE}
          total={intentTotal}
          onPageChange={setIntentOffset}
        />
      )}
      {channelDialogOpen && (
        <CreateChannelDialog
          orgId={orgId}
          onClose={() => setChannelDialogOpen(false)}
          onCreated={(name) => {
            setChannelDialogOpen(false);
            setNotice(t('payments.createChannelSuccess', { name }));
            void loadChannels();
          }}
        />
      )}
      {intentDialogOpen && (
        <CreateIntentDialog
          orgId={orgId}
          channels={channels}
          onClose={() => setIntentDialogOpen(false)}
          onCreated={(id) => {
            setIntentDialogOpen(false);
            setNotice(t('payments.createIntentSuccess', { id }));
            setIntentOffset(0);
            // Re-fetch from the first page so a new intent is visible.
            void api
              .get<{ intents?: PaymentIntent[]; pageMeta?: PageMeta }>(
                `/api/v1/admin/billing/payment-intents?page.offset=0&page.limit=${PAGE_SIZE}`,
                orgId,
              )
              .then((data) => {
                setIntents(data.intents || []);
                setIntentTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
              })
              .catch(() => {});
          }}
        />
      )}
    </div>
  );
}

function CreateChannelDialog({
  orgId,
  onClose,
  onCreated,
}: {
  orgId: string;
  onClose: () => void;
  onCreated: (name: string) => void;
}) {
  const api = useApi();
  const { t } = useI18n();
  const [channelId, setChannelId] = useState('');
  const [type, setType] = useState('mock');
  const [displayName, setDisplayName] = useState('');
  const [secretKey, setSecretKey] = useState('');
  const [webhookSecret, setWebhookSecret] = useState('');
  const [wechatAppId, setWechatAppId] = useState('');
  const [wechatMchId, setWechatMchId] = useState('');
  const [wechatMerchantSerial, setWechatMerchantSerial] = useState('');
  const [wechatPrivateKey, setWechatPrivateKey] = useState('');
  const [wechatApiV3Key, setWechatApiV3Key] = useState('');
  const [wechatPlatformSerial, setWechatPlatformSerial] = useState('');
  const [wechatPlatformCert, setWechatPlatformCert] = useState('');
  const [alipayAppId, setAlipayAppId] = useState('');
  const [alipayPrivateKey, setAlipayPrivateKey] = useState('');
  const [alipayPublicKey, setAlipayPublicKey] = useState('');
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const callbackUrl = `${origin}/api/v1/billing/payment-callbacks/${
    channelId.trim() || '<channel-id>'
  }`;
  const [successUrl, setSuccessUrl] = useState(
    `${origin}/admin/billing/payments?checkout=success&session_id={CHECKOUT_SESSION_ID}`,
  );
  const [cancelUrl, setCancelUrl] = useState(
    `${origin}/admin/billing/payments?checkout=cancel`,
  );
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    if (!channelId.trim()) {
      setError(t('payments.channelIdRequired'));
      return;
    }
    if (!type.trim()) {
      setError(t('payments.channelTypeRequired'));
      return;
    }
    if (!displayName.trim()) {
      setError(t('payments.displayNameRequired'));
      return;
    }
    if (type === 'stripe') {
      if (!secretKey.trim()) {
        setError(t('payments.stripeSecretRequired'));
        return;
      }
      if (!webhookSecret.trim()) {
        setError(t('payments.stripeWebhookSecretRequired'));
        return;
      }
      if (!successUrl.trim()) {
        setError(t('payments.stripeSuccessUrlRequired'));
        return;
      }
    }
    if (type === 'wechat' && (!wechatAppId.trim() || !wechatMchId.trim() || !wechatMerchantSerial.trim() ||
      !wechatPrivateKey.trim() || !wechatApiV3Key.trim() || !wechatPlatformSerial.trim() || !wechatPlatformCert.trim())) {
      setError(t('payments.wechatConfigRequired'));
      return;
    }
    if (type === 'alipay' && (!alipayAppId.trim() || !alipayPrivateKey.trim() || !alipayPublicKey.trim())) {
      setError(t('payments.alipayConfigRequired'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const payload: Record<string, unknown> = {
        channelId: channelId.trim(),
        type: type.trim(),
        displayName: displayName.trim(),
      };
      if (type === 'stripe') {
        payload.stripe = {
          secretKey: secretKey.trim(),
          webhookSecret: webhookSecret.trim(),
          successUrl: successUrl.trim(),
          cancelUrl: cancelUrl.trim(),
        };
      }
      if (type === 'wechat') {
        payload.wechat = {
          appId: wechatAppId.trim(),
          mchId: wechatMchId.trim(),
          merchantSerialNo: wechatMerchantSerial.trim(),
          merchantPrivateKey: wechatPrivateKey.trim(),
          apiV3Key: wechatApiV3Key.trim(),
          platformSerialNo: wechatPlatformSerial.trim(),
          platformCertificate: wechatPlatformCert.trim(),
          notifyUrl: callbackUrl,
        };
      }
      if (type === 'alipay') {
        payload.alipay = {
          appId: alipayAppId.trim(),
          merchantPrivateKey: alipayPrivateKey.trim(),
          alipayPublicKey: alipayPublicKey.trim(),
          notifyUrl: callbackUrl,
        };
      }
      const res = await api.post<{ channel?: PaymentChannel }>(
        '/api/v1/admin/billing/payment-channels',
        orgId,
        payload,
      );
      onCreated(res.channel?.displayName || displayName.trim());
    } catch (e) {
      setError(e instanceof Error ? e.message : t('payments.createChannelFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('payments.createChannelTitle')} onClose={onClose} testId="create-channel-dialog">
      {error && <ErrorBanner message={error} />}
      <label>
        {t('payments.fieldChannelId')}
        <input
          data-testid="payment-channel-id"
          value={channelId}
          onChange={(e) => setChannelId(e.target.value)}
          placeholder="mock"
        />
      </label>
      <label>
        {t('payments.fieldChannelType')}
        <select
          data-testid="payment-channel-type"
          value={type}
          onChange={(e) => setType(e.target.value)}
        >
          <option value="mock">{t('payments.typeMock')}</option>
          <option value="stripe">{t('payments.typeStripe')}</option>
          <option value="wechat">{t('payments.typeWechat')}</option>
          <option value="alipay">{t('payments.typeAlipay')}</option>
        </select>
      </label>
      <label>
        {t('payments.fieldDisplayName')}
        <input
          data-testid="payment-channel-display-name"
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
        />
      </label>
      {type === 'stripe' && (
        <>
          <label>
            {t('payments.fieldStripeSecretKey')}
            <input
              type="password"
              autoComplete="off"
              data-testid="payment-stripe-secret-key"
              value={secretKey}
              onChange={(e) => setSecretKey(e.target.value)}
              placeholder="sk_live_... / sk_test_..."
            />
            <span className="field-hint">{t('payments.hintStripeSecretKey')}</span>
          </label>
          <label>
            {t('payments.fieldStripeWebhookSecret')}
            <input
              type="password"
              autoComplete="off"
              data-testid="payment-stripe-webhook-secret"
              value={webhookSecret}
              onChange={(e) => setWebhookSecret(e.target.value)}
              placeholder="whsec_..."
            />
            <span className="field-hint">{t('payments.hintStripeWebhookSecret')}</span>
          </label>
          <label>
            {t('payments.fieldStripeSuccessUrl')}
            <input
              type="url"
              data-testid="payment-stripe-success-url"
              value={successUrl}
              onChange={(e) => setSuccessUrl(e.target.value)}
            />
            <span className="field-hint">{t('payments.hintStripeSuccessUrl')}</span>
          </label>
          <label>
            {t('payments.fieldStripeCancelUrl')}
            <input
              type="url"
              data-testid="payment-stripe-cancel-url"
              value={cancelUrl}
              onChange={(e) => setCancelUrl(e.target.value)}
            />
          </label>
          <div className="field-hint" data-testid="payment-stripe-webhook-path">
            {t('payments.hintStripeWebhookEndpoint', {
              url: `${origin}/api/v1/billing/payment-callbacks/${
                channelId.trim() || '<channel-id>'
              }`,
            })}
          </div>
          <div className="field-hint">{t('payments.hintStripeWebhookEvents')}</div>
        </>
      )}
      {type === 'wechat' && (
        <>
          <label>
            {t('payments.fieldWechatAppId')}
            <input data-testid="payment-wechat-app-id" value={wechatAppId} onChange={(e) => setWechatAppId(e.target.value)} />
          </label>
          <label>
            {t('payments.fieldWechatMchId')}
            <input data-testid="payment-wechat-mch-id" value={wechatMchId} onChange={(e) => setWechatMchId(e.target.value)} />
          </label>
          <label>
            {t('payments.fieldWechatMerchantSerial')}
            <input data-testid="payment-wechat-merchant-serial" value={wechatMerchantSerial} onChange={(e) => setWechatMerchantSerial(e.target.value)} />
          </label>
          <label>
            {t('payments.fieldWechatPrivateKey')}
            <textarea rows={3} data-testid="payment-wechat-private-key" value={wechatPrivateKey} onChange={(e) => setWechatPrivateKey(e.target.value)} />
            <span className="field-hint">{t('payments.hintWechatPrivateKey')}</span>
          </label>
          <label>
            {t('payments.fieldWechatApiV3Key')}
            <input type="password" autoComplete="off" data-testid="payment-wechat-api-v3-key" value={wechatApiV3Key} onChange={(e) => setWechatApiV3Key(e.target.value)} />
            <span className="field-hint">{t('payments.hintWechatApiV3Key')}</span>
          </label>
          <label>
            {t('payments.fieldWechatPlatformSerial')}
            <input data-testid="payment-wechat-platform-serial" value={wechatPlatformSerial} onChange={(e) => setWechatPlatformSerial(e.target.value)} />
          </label>
          <label>
            {t('payments.fieldWechatPlatformCert')}
            <textarea rows={3} data-testid="payment-wechat-platform-cert" value={wechatPlatformCert} onChange={(e) => setWechatPlatformCert(e.target.value)} />
            <span className="field-hint">{t('payments.hintWechatPlatformCert')}</span>
          </label>
          <div className="field-hint" data-testid="payment-wechat-webhook-path">
            {t('payments.hintProviderNotifyUrl', { url: callbackUrl })}
          </div>
        </>
      )}
      {type === 'alipay' && (
        <>
          <label>
            {t('payments.fieldAlipayAppId')}
            <input data-testid="payment-alipay-app-id" value={alipayAppId} onChange={(e) => setAlipayAppId(e.target.value)} />
          </label>
          <label>
            {t('payments.fieldAlipayPrivateKey')}
            <textarea rows={3} data-testid="payment-alipay-private-key" value={alipayPrivateKey} onChange={(e) => setAlipayPrivateKey(e.target.value)} />
            <span className="field-hint">{t('payments.hintAlipayPrivateKey')}</span>
          </label>
          <label>
            {t('payments.fieldAlipayPublicKey')}
            <textarea rows={3} data-testid="payment-alipay-public-key" value={alipayPublicKey} onChange={(e) => setAlipayPublicKey(e.target.value)} />
            <span className="field-hint">{t('payments.hintAlipayPublicKey')}</span>
          </label>
          <div className="field-hint" data-testid="payment-alipay-webhook-path">
            {t('payments.hintProviderNotifyUrl', { url: callbackUrl })}
          </div>
        </>
      )}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="payment-channel-create-submit"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? t('common.creating') : t('common.create')}
        </button>
      </div>
    </Dialog>
  );
}

function CreateIntentDialog({
  orgId,
  channels,
  onClose,
  onCreated,
}: {
  orgId: string;
  channels: PaymentChannel[];
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  const api = useApi();
  const { t } = useI18n();
  const [accounts, setAccounts] = useState<
    { accountId: string; organizationId: string; organizationName?: string }[]
  >([]);
  const [accountId, setAccountId] = useState('');
  const [amount, setAmount] = useState('');
  const [channel, setChannel] = useState('');
  const [reference, setReference] = useState('');
  const [idempotencyKey] = useState(
    () => `console-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
  );
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const enabledChannels = channels.filter((c) => c.enabled);

  useEffect(() => {
    let active = true;
    api
      .get<{
        accounts?: {
          accountId: string;
          organizationId: string;
          organizationName?: string;
        }[];
      }>('/api/v1/admin/billing/accounts?page.limit=100', orgId)
      .then((data) => {
        if (!active) return;
        const rows = data.accounts || [];
        setAccounts(rows);
        setAccountId((current) => current || rows[0]?.accountId || '');
      })
      .catch(() => {
        // The selector can still be empty; submit reports the missing account.
      });
    return () => {
      active = false;
    };
  }, [api, orgId]);

  useEffect(() => {
    setChannel((current) => {
      if (current && enabledChannels.some((c) => c.channelId === current)) return current;
      return enabledChannels[0]?.channelId || '';
    });
  }, [channels]); // enabledChannels is derived from channels

  const submit = async () => {
    if (!accountId) {
      setError(t('payments.accountRequired'));
      return;
    }
    const parsed = parseFloat(amount);
    if (!Number.isFinite(parsed) || parsed <= 0) {
      setError(t('payments.amountInvalid'));
      return;
    }
    if (!channel) {
      setError(t('payments.channelRequired'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await api.post<{ intent?: PaymentIntent }>(
        '/api/v1/admin/billing/payment-intents',
        orgId,
        {
          accountId,
          amountCents: Math.round(parsed * 100),
          channel,
          idempotencyKey,
          reference,
        },
      );
      onCreated(res.intent?.intentId || idempotencyKey);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('payments.createIntentFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('payments.createIntentTitle')} onClose={onClose} testId="create-intent-dialog">
      {error && <ErrorBanner message={error} />}
      <label>
        {t('payments.fieldAccount')}
        <select
          data-testid="payment-intent-account"
          value={accountId}
          onChange={(e) => setAccountId(e.target.value)}
        >
          <option value="">{t('payments.selectAccount')}</option>
          {accounts.map((a) => (
            <option key={a.accountId} value={a.accountId}>
              {a.organizationName || a.organizationId} — {a.accountId}
            </option>
          ))}
        </select>
      </label>
      <label>
        {t('payments.fieldAmountCurrency', { currency: displayCurrencyLabel() })}
        <input
          type="number"
          min="0.01"
          step="0.01"
          data-testid="payment-intent-amount"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      </label>
      <label>
        {t('payments.colChannel')}
        <select
          data-testid="payment-intent-channel"
          value={channel}
          onChange={(e) => setChannel(e.target.value)}
        >
          {enabledChannels.length === 0 && (
            <option value="">{t('payments.noEnabledChannels')}</option>
          )}
          {enabledChannels.map((c) => (
            <option key={c.channelId} value={c.channelId}>
              {c.displayName || c.channelId}
            </option>
          ))}
        </select>
      </label>
      <label>
        {t('payments.fieldReference')}
        <input
          data-testid="payment-intent-reference"
          value={reference}
          onChange={(e) => setReference(e.target.value)}
        />
      </label>
      <label>
        {t('payments.fieldIdempotencyKey')}
        <input data-testid="payment-intent-idempotency-key" value={idempotencyKey} readOnly />
      </label>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="payment-intent-create-submit"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? t('common.creating') : t('common.create')}
        </button>
      </div>
    </Dialog>
  );
}
