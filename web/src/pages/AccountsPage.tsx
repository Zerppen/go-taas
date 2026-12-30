// Billing accounts page: per-org prepaid/postpaid accounts with
// recharge, quota editing and the transaction ledger.
// Implements docs/design/balance-quota.md FR1-FR6.

import { useCallback, useEffect, useState } from 'react';
import {
  api,
  formatTime,
  type BillingAccount,
  type BillingTransaction,
  type OrganizationSummary,
  type PageMeta,
} from '../api';
import { displayCurrencyLabel, formatMoney } from '../display';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { Dialog, ErrorBanner, Pagination, RowActionsMenu, Toast, usePolling } from '../components';

interface AccountsResponse {
  response: { code: number; message: string };
  accounts: BillingAccount[];
  pageMeta?: PageMeta;
}

interface TransactionsResponse {
  response: { code: number; message: string };
  transactions: BillingTransaction[];
  pageMeta?: PageMeta;
}

const PAGE_SIZE = 20;

// modeBadge renders the localized prepaid/postpaid mode badge.
function modeBadge(mode: string, label: string) {
  return <span className={`badge ${mode}`} data-testid={`mode-badge-${mode}`}>{label}</span>;
}

// centsToInput converts an int64-cents string to an editable display amount.
function centsToInput(cents: string | undefined): string {
  const n = Number(cents || '0');
  if (!Number.isFinite(n)) return '0';
  return String(n / 100);
}

export default function AccountsPage() {
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const [accounts, setAccounts] = useState<BillingAccount[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [rechargeFor, setRechargeFor] = useState<BillingAccount | null>(null);
  const [quotaFor, setQuotaFor] = useState<BillingAccount | null>(null);
  const [detail, setDetail] = useState<BillingAccount | null>(null);
  const [creating, setCreating] = useState(false);

  const load = useCallback(async () => {
    setError('');
    try {
      const params = new URLSearchParams({
        'page.offset': String(offset),
        'page.limit': String(PAGE_SIZE),
      });
      if (query.trim()) params.set('query', query.trim());
      const data = await api.get<AccountsResponse>(
        `/api/v1/admin/billing/accounts?${params.toString()}`,
        orgId,
      );
      setAccounts(data.accounts || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('accounts.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, offset, query, t]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  usePolling(() => void load(), 60_000, true);

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('accounts.title')}</h1>
          <div className="subtitle">{t('accounts.subtitle')}</div>
        </div>
        <button data-testid="create-account-button" onClick={() => setCreating(true)}>
          {t('accounts.create')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      <Toast message={notice} onDismiss={() => setNotice('')} testId="accounts-toast" />

      <div className="toolbar" style={{ marginBottom: 14 }}>
        <input
          type="text"
          data-testid="accounts-search"
          placeholder={t('accounts.searchPlaceholder')}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setOffset(0);
          }}
        />
        <span className="muted small">{t('accounts.fleetHint')}</span>
      </div>

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : accounts.length === 0 ? (
          <div className="empty-state" data-testid="accounts-empty">
            {t('accounts.empty')}
          </div>
        ) : (
          <table className="data" data-testid="accounts-table">
            <thead>
              <tr>
                <th>{t('accounts.colOrganization')}</th>
                <th>{t('accounts.colAccount')}</th>
                <th>{t('accounts.colMode')}</th>
                <th>{t('accounts.colBalance')}</th>
                <th>{t('accounts.colSpendLimit')}</th>
                <th>{t('accounts.colCycleStart')}</th>
                <th className="col-actions">{t('common.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {accounts.map((a) => (
                <tr key={a.accountId} data-testid={`account-row-${a.accountId}`}>
                  <td>
                    <strong>{a.organizationName || a.organizationId}</strong>
                    <div className="muted small mono">{a.organizationId}</div>
                    {a.organizationState && a.organizationState !== 'active' && (
                      <span className="badge disabled">{tEnum('state', a.organizationState)}</span>
                    )}
                  </td>
                  <td>
                    <strong className="mono">{a.accountId}</strong>
                    <div className="muted small">{a.currency}</div>
                  </td>
                  <td>{modeBadge(a.mode, tEnum('state', a.mode))}</td>
                  <td>
                    {a.mode === 'prepaid' ? (
                      <span data-testid={`account-balance-${a.accountId}`}>
                        {formatMoney(a.balanceCents, a.currency)}
                      </span>
                    ) : (
                      <span>
                        {formatMoney(a.usedThisCycleCents, a.currency)} /{' '}
                        {Number(a.monthlyQuotaCents) > 0
                          ? formatMoney(a.monthlyQuotaCents, a.currency)
                          : t('common.unlimited')}
                        {Number(a.monthlyQuotaCents) > 0 && (
                          <progress
                            value={a.quotaUsagePercent}
                            max={100}
                            data-testid={`quota-progress-${a.accountId}`}
                          />
                        )}
                      </span>
                    )}
                  </td>
                  <td data-testid={`spend-limit-cell-${a.accountId}`}>
                    {Number(a.monthlySpendLimitCents || '0') > 0 ? (
                      <span>
                        {formatMoney(a.spentThisCycleCents || '0')} /{' '}
                        {formatMoney(a.monthlySpendLimitCents || '0')}
                        <progress
                          value={a.spendLimitUsagePercent || 0}
                          max={100}
                          data-testid={`spend-limit-progress-${a.accountId}`}
                        />
                      </span>
                    ) : (
                      <span className="muted">{t('accounts.noSpendLimit')}</span>
                    )}
                  </td>
                  <td>{formatTime(a.cycleStartedAt)}</td>
                  <td>
                    <RowActionsMenu
                      label={t('common.actionsFor', {
                        name: a.organizationId || a.accountId,
                      })}
                      testId={`account-actions-${a.accountId}`}
                      actions={[
                        {
                          key: `recharge-button-${a.accountId}`,
                          label: t('accounts.recharge'),
                          onClick: () => setRechargeFor(a),
                        },
                        {
                          key: `quota-button-${a.accountId}`,
                          label: t('accounts.setQuota'),
                          onClick: () => setQuotaFor(a),
                        },
                        {
                          key: `detail-button-${a.accountId}`,
                          label: t('common.detail'),
                          onClick: () => setDetail(a),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {total > PAGE_SIZE && (
          <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
        )}
      </div>

      {creating && (
        <CreateAccountDialog
          orgId={orgId}
          onClose={() => setCreating(false)}
          onCreated={(name) => {
            setCreating(false);
            setNotice(t('accounts.createSuccess', { name }));
            void load();
          }}
        />
      )}
      {rechargeFor && (
        <RechargeDialog
          orgId={rechargeFor.organizationId}
          account={rechargeFor}
          onClose={() => setRechargeFor(null)}
          onDone={(name) => {
            setRechargeFor(null);
            setNotice(t('accounts.rechargeSuccess', { name }));
            void load();
          }}
        />
      )}
      {quotaFor && (
        <QuotaDialog
          orgId={quotaFor.organizationId}
          account={quotaFor}
          onClose={() => setQuotaFor(null)}
          onDone={(name) => {
            setQuotaFor(null);
            setNotice(t('accounts.updateSuccess', { name }));
            void load();
          }}
        />
      )}
      {detail && (
        <AccountDetailDialog
          orgId={detail.organizationId}
          account={detail}
          onClose={() => setDetail(null)}
        />
      )}
    </div>
  );
}

// CreateAccountDialog creates the org's first account (FR1).
function CreateAccountDialog({
  orgId,
  onClose,
  onCreated,
}: {
  orgId: string;
  onClose: () => void;
  onCreated: (name: string) => void;
}) {
  const { t, tEnum } = useI18n();
  const [organizations, setOrganizations] = useState<OrganizationSummary[]>([]);
  const [organizationId, setOrganizationId] = useState(orgId || '');
  const [mode, setMode] = useState('prepaid');
  const [initialBalance, setInitialBalance] = useState('');
  const [quota, setQuota] = useState('');
  const [policy, setPolicy] = useState('block');
  const [spendLimit, setSpendLimit] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let active = true;
    api
      .get<{ organizations?: OrganizationSummary[] }>(
        '/api/v1/admin/tenancy/organizations?page.limit=100&state=active',
        orgId,
      )
      .then((data) => {
        if (!active) return;
        const rows = data.organizations || [];
        setOrganizations(rows);
        setOrganizationId((current) => {
          if (current && rows.some((row) => row.organizationId === current)) return current;
          const fallback = orgId && rows.some((row) => row.organizationId === orgId)
            ? orgId
            : rows[0]?.organizationId || '';
          return fallback;
        });
      })
      .catch(() => {
        // The create form can still submit an explicitly typed organization id.
      });
    return () => { active = false; };
  }, [orgId]);

  const submit = async () => {
    setBusy(true);
    setError('');
    try {
      if (!organizationId.trim()) {
        setError(t('accounts.organizationRequired'));
        setBusy(false);
        return;
      }
      const body: Record<string, unknown> = {
        organizationId: organizationId.trim(),
        mode,
        overdrawPolicy: policy,
      };
      if (mode === 'prepaid' && initialBalance !== '') {
        body.initialBalanceCents = Math.round(parseFloat(initialBalance) * 100);
      }
      if (mode === 'postpaid' && quota !== '') {
        body.monthlyQuotaCents = Math.round(parseFloat(quota) * 100);
      }
      if (spendLimit !== '') {
        body.monthlySpendLimitCents = Math.round(parseFloat(spendLimit) * 100);
      }
      const res = await api.post<{ account?: BillingAccount }>(
        '/api/v1/admin/billing/accounts',
        orgId,
        body,
      );
      onCreated(res.account?.accountId || organizationId);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('accounts.createFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('accounts.createTitle')} onClose={onClose} testId="create-account-dialog">
      {error && <ErrorBanner message={error} />}
      <label>
        {t('accounts.fieldOrganization')}
        <select
          value={organizationId}
          data-testid="create-organization-select"
          onChange={(e) => setOrganizationId(e.target.value)}
        >
          {organizations.length === 0 && (
            <option value={organizationId}>{organizationId || t('accounts.selectOrganization')}</option>
          )}
          {organizations.map((org) => (
            <option key={org.organizationId} value={org.organizationId}>
              {org.displayName} — {org.organizationId}
            </option>
          ))}
        </select>
      </label>
      <label>
        {t('accounts.fieldMode')}
        <select
          value={mode}
          data-testid="create-mode-select"
          onChange={(e) => setMode(e.target.value)}
        >
          <option value="prepaid">{tEnum('state', 'prepaid')}</option>
          <option value="postpaid">{tEnum('state', 'postpaid')}</option>
        </select>
      </label>
      {mode === 'prepaid' ? (
        <label>
          {t('accounts.fieldOpeningBalance')}
          <input
            type="number"
            min="0"
            step="0.01"
            placeholder={t('accounts.placeholderAmount')}
            data-testid="create-initial-balance"
            value={initialBalance}
            onChange={(e) => setInitialBalance(e.target.value)}
          />
        </label>
      ) : (
        <>
          <label>
            {t('accounts.fieldMonthlyQuota')}
            <input
              type="number"
              min="0"
              step="0.01"
              placeholder={t('accounts.placeholderAmount')}
              data-testid="create-quota"
              value={quota}
              onChange={(e) => setQuota(e.target.value)}
            />
          </label>
          <label>
            {t('accounts.fieldOverdraw')}
            <select
              value={policy}
              data-testid="create-policy-select"
              onChange={(e) => setPolicy(e.target.value)}
            >
              <option value="block">{tEnum('state', 'block')}</option>
              <option value="warn">{tEnum('state', 'warn')}</option>
            </select>
          </label>
        </>
      )}
      <label>
        {t('accounts.fieldSpendLimit')}
        <input
          type="number"
          min="0"
          step="0.01"
          placeholder={t('accounts.placeholderAmount')}
          data-testid="spend-limit-input"
          value={spendLimit}
          onChange={(e) => setSpendLimit(e.target.value)}
        />
      </label>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="create-account-submit"
          disabled={busy}
          onClick={() => void submit()}
        >
          {t('common.create')}
        </button>
      </div>
    </Dialog>
  );
}

// RechargeDialog credits a prepaid balance; one idempotency key is
// generated per submit so retries converge (FR3).
function RechargeDialog({
  orgId,
  account,
  onClose,
  onDone,
}: {
  orgId: string;
  account: BillingAccount;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const { t } = useI18n();
  const [amount, setAmount] = useState('');
  const [note, setNote] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    setBusy(true);
    setError('');
    try {
      await api.post(
        `/api/v1/admin/billing/accounts/${account.accountId}/recharge`,
        orgId,
        {
          amountCents: Math.round(parseFloat(amount) * 100),
          idempotencyKey: `console-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
          note,
        },
      );
      onDone(account.accountId);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('accounts.rechargeFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      title={t('accounts.rechargeTitle', { accountId: account.accountId })}
      onClose={onClose}
      testId="recharge-dialog"
    >
      {error && <ErrorBanner message={error} />}
      <div className="muted">
        {t('accounts.rechargeBalance', { balance: formatMoney(account.balanceCents), currency: displayCurrencyLabel() })}
      </div>
      <label>
        {t('accounts.fieldAmount', { currency: displayCurrencyLabel() })}
        <input
          type="number"
          min="0.01"
          step="0.01"
          data-testid="recharge-amount"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      </label>
      <label>
        {t('accounts.fieldNote')}
        <input
          type="text"
          maxLength={128}
          placeholder={t('accounts.placeholderNote')}
          data-testid="recharge-note"
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      </label>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="recharge-submit"
          disabled={busy}
          onClick={() => void submit()}
        >
          {t('accounts.recharge')}
        </button>
      </div>
    </Dialog>
  );
}

// QuotaDialog edits mode, quota and overdraw policy (FR2).
function QuotaDialog({
  orgId,
  account,
  onClose,
  onDone,
}: {
  orgId: string;
  account: BillingAccount;
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const { t, tEnum } = useI18n();
  const [mode, setMode] = useState(account.mode);
  const [quota, setQuota] = useState(
    Number(account.monthlyQuotaCents) > 0
      ? (Number(account.monthlyQuotaCents) / 100).toFixed(2)
      : '0',
  );
  const [policy, setPolicy] = useState(account.overdrawPolicy || 'block');
  const [autoEnabled, setAutoEnabled] = useState(Boolean(account.autoRechargeEnabled));
  const [autoThreshold, setAutoThreshold] = useState(
    centsToInput(account.autoRechargeThresholdCents),
  );
  const [autoTopup, setAutoTopup] = useState(centsToInput(account.autoRechargeTopupCents));
  const [autoDailyCap, setAutoDailyCap] = useState(
    centsToInput(account.autoRechargeDailyCapCents),
  );
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    setBusy(true);
    setError('');
    try {
      await api.put(`/api/v1/admin/billing/accounts/${account.accountId}`, orgId, {
        mode,
        monthlyQuotaCents: Math.round(parseFloat(quota || '0') * 100),
        overdrawPolicy: policy,
        autoRechargeEnabled: autoEnabled,
        autoRechargeThresholdCents: Math.round(parseFloat(autoThreshold || '0') * 100),
        autoRechargeTopupCents: Math.round(parseFloat(autoTopup || '0') * 100),
        autoRechargeDailyCapCents: Math.round(parseFloat(autoDailyCap || '0') * 100),
      });
      onDone(account.accountId);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('accounts.updateFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('accounts.quotaTitle', { accountId: account.accountId })} onClose={onClose} testId="quota-dialog">
      {error && <ErrorBanner message={error} />}
      <label>
        {t('accounts.fieldMode')}
        <select
          value={mode}
          data-testid="quota-mode-select"
          onChange={(e) => setMode(e.target.value)}
        >
          <option value="prepaid">{tEnum('state', 'prepaid')}</option>
          <option value="postpaid">{tEnum('state', 'postpaid')}</option>
        </select>
      </label>
      <label>
        {t('accounts.fieldMonthlyQuota2', { currency: displayCurrencyLabel() })}
        <input
          type="number"
          min="0"
          step="0.01"
          data-testid="quota-input"
          value={quota}
          onChange={(e) => setQuota(e.target.value)}
        />
      </label>
      <label>
        {t('accounts.fieldOverdraw')}
        <select
          value={policy}
          data-testid="quota-policy-select"
          onChange={(e) => setPolicy(e.target.value)}
        >
          <option value="block">{tEnum('state', 'block')}</option>
          <option value="warn">{tEnum('state', 'warn')}</option>
        </select>
      </label>
      <fieldset>
        <legend>{t('accounts.autoRecharge')}</legend>
        <div className="muted small">{t('accounts.autoRechargeHint')}</div>
        <label className="checkbox">
          <input
            type="checkbox"
            data-testid="quota-auto-recharge-enabled"
            checked={autoEnabled}
            onChange={(e) => setAutoEnabled(e.target.checked)}
          />
          {t('accounts.fieldAutoRechargeEnabled')}
        </label>
        <label>
          {t('accounts.fieldAutoRechargeThreshold', { currency: displayCurrencyLabel() })}
          <input
            type="number"
            min="0"
            step="0.01"
            data-testid="quota-auto-recharge-threshold"
            value={autoThreshold}
            onChange={(e) => setAutoThreshold(e.target.value)}
          />
        </label>
        <label>
          {t('accounts.fieldAutoRechargeTopup', { currency: displayCurrencyLabel() })}
          <input
            type="number"
            min="0"
            step="0.01"
            data-testid="quota-auto-recharge-topup"
            value={autoTopup}
            onChange={(e) => setAutoTopup(e.target.value)}
          />
        </label>
        <label>
          {t('accounts.fieldAutoRechargeDailyCap', { currency: displayCurrencyLabel() })}
          <input
            type="number"
            min="0"
            step="0.01"
            data-testid="quota-auto-recharge-daily-cap"
            value={autoDailyCap}
            onChange={(e) => setAutoDailyCap(e.target.value)}
          />
        </label>
      </fieldset>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button data-testid="quota-submit" disabled={busy} onClick={() => void submit()}>
          {t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}

// AccountDetailDialog shows the account snapshot and its ledger with
// a type filter (FR4/FR6).
function AccountDetailDialog({
  orgId,
  account,
  onClose,
}: {
  orgId: string;
  account: BillingAccount;
  onClose: () => void;
}) {
  const { t, tEnum } = useI18n();
  const [transactions, setTransactions] = useState<BillingTransaction[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [typeFilter, setTypeFilter] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    setLoading(true);
    const params = new URLSearchParams({
      account_id: account.accountId,
      'page.offset': String(offset),
      'page.limit': String(PAGE_SIZE),
    });
    if (typeFilter) params.set('type', typeFilter);
    api
      .get<TransactionsResponse>(
        `/api/v1/admin/billing/transactions?${params.toString()}`,
        orgId,
      )
      .then((data) => {
        setTransactions(data.transactions || []);
        setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
      })
      .catch((e) => setError(e instanceof Error ? e.message : t('accounts.transactionsFailed')))
      .finally(() => setLoading(false));
  }, [orgId, account.accountId, offset, typeFilter, t]);

  usePolling(
    () => {
      const params = new URLSearchParams({
        account_id: account.accountId,
        'page.offset': String(offset),
        'page.limit': String(PAGE_SIZE),
      });
      if (typeFilter) params.set('type', typeFilter);
      api
        .get<TransactionsResponse>(
          `/api/v1/admin/billing/transactions?${params.toString()}`,
          orgId,
        )
        .then((data) => setTransactions(data.transactions || []))
        .catch(() => {
          // Polling errors keep the last snapshot.
        });
    },
    60_000,
    true,
  );

  return (
    <Dialog title={t('accounts.detailTitle', { accountId: account.accountId })} onClose={onClose} testId="account-detail">
      {error && <ErrorBanner message={error} />}
      <div className="detail-grid">
        <div>
          <div className="muted">{t('accounts.fieldMode')}</div>
          <div>{modeBadge(account.mode, tEnum('state', account.mode))}</div>
        </div>
        <div>
          <div className="muted">{t('accounts.balance')}</div>
          <div data-testid="detail-balance">
            {formatMoney(account.balanceCents, account.currency)}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.monthlyQuota')}</div>
          <div data-testid="detail-quota">
            {Number(account.monthlyQuotaCents) > 0
              ? formatMoney(account.monthlyQuotaCents, account.currency)
              : t('common.unlimited')}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.usedThisCycle')}</div>
          <div data-testid="detail-used">
            {formatMoney(account.usedThisCycleCents, account.currency)}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.remaining')}</div>
          <div data-testid="detail-remaining">
            {formatMoney(account.remainingCents)}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.cycleStart')}</div>
          <div>{formatTime(account.cycleStartedAt)}</div>
        </div>
        <div>
          <div className="muted">{t('accounts.autoRecharge')}</div>
          <div data-testid="detail-auto-recharge-state">
            {account.autoRechargeEnabled
              ? t('accounts.autoRechargeOn')
              : t('accounts.autoRechargeOff')}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.autoRechargeThresholdLabel')}</div>
          <div data-testid="detail-auto-recharge-threshold">
            {formatMoney(account.autoRechargeThresholdCents || '0', account.currency)}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.autoRechargeTopupLabel')}</div>
          <div data-testid="detail-auto-recharge-topup">
            {formatMoney(account.autoRechargeTopupCents || '0', account.currency)}
          </div>
        </div>
        <div>
          <div className="muted">{t('accounts.autoRechargeDailyCapLabel')}</div>
          <div data-testid="detail-auto-recharge-daily-cap">
            {Number(account.autoRechargeDailyCapCents || '0') > 0
              ? formatMoney(account.autoRechargeDailyCapCents, account.currency)
              : t('common.unlimited')}
          </div>
        </div>
      </div>

      <h3>{t('accounts.transactions')}</h3>
      <label>
        {t('accounts.fieldType')}
        <select
          value={typeFilter}
          data-testid="transaction-type-filter"
          onChange={(e) => {
            setOffset(0);
            setTypeFilter(e.target.value);
          }}
        >
          <option value="">{t('accounts.typeAll')}</option>
          <option value="recharge">{t('accounts.typeRecharge')}</option>
          <option value="deduction">{t('accounts.typeDeduction')}</option>
          <option value="refund">{t('accounts.typeRefund')}</option>
        </select>
      </label>
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : transactions.length === 0 ? (
        <div className="empty-state" data-testid="transactions-empty">
          {t('accounts.transactionsEmpty')}
        </div>
      ) : (
        <table className="data" data-testid="transactions-table">
          <thead>
            <tr>
              <th>{t('accounts.colTime')}</th>
              <th>{t('accounts.colType')}</th>
              <th>{t('accounts.colAmount')}</th>
              <th>{t('accounts.colBalanceAfter')}</th>
              <th>{t('accounts.colReference')}</th>
            </tr>
          </thead>
          <tbody>
            {transactions.map((tx) => (
              <tr key={tx.transactionId} data-testid={`transaction-row-${tx.transactionId}`}>
                <td>{formatTime(tx.createdAt)}</td>
                <td>
                  <span className={`badge ${tx.type}`}>{tEnum('state', tx.type)}</span>
                </td>
                <td>{formatMoney(tx.amountCents)}</td>
                <td>{formatMoney(tx.balanceAfterCents)}</td>
                <td className="mono">{tx.reference || tx.idempotencyKey}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {total > PAGE_SIZE && (
        <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
      )}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.close')}
        </button>
      </div>
    </Dialog>
  );
}
