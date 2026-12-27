// Admin Invoices page (feature-14): invoice list, generate, download.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { formatTime, type PageMeta } from '../api';
import { useI18n } from '../i18n';
import { formatMoney } from '../display';
import { Dialog, ErrorBanner, Pagination, Toast } from '../components';

const PAGE_SIZE = 20;

interface Invoice {
  invoiceId: string;
  billId: string;
  organizationId: string;
  periodStart: string;
  periodEnd: string;
  totalCents: string;
  currency: string;
  status: string;
  issuedAt: string;
  paidAt: string;
}

export default function BillingInvoicesPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const [invoices, setInvoices] = useState<Invoice[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [generateOpen, setGenerateOpen] = useState(false);

  const load = useCallback(
    async (nextOffset: number) => {
      const params = new URLSearchParams({
        'page.offset': String(nextOffset),
        'page.limit': String(PAGE_SIZE),
      });
      try {
        const data = await api.get<{ invoices?: Invoice[]; pageMeta?: PageMeta }>(
          `/api/v1/admin/billing/invoices?${params.toString()}`,
          orgId,
        );
        setInvoices(data.invoices || []);
        setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
      } catch (e) {
        setError(e instanceof Error ? e.message : t('invoices.loadFailed'));
      }
    },
    [api, orgId, t],
  );

  useEffect(() => {
    void load(offset);
  }, [load, offset]);

  // A different organization is a different ledger: start at its first page.
  useEffect(() => {
    setOffset(0);
  }, [orgId]);

  const invoiceAction = async (invoiceId: string, action: 'mark-paid' | 'void') => {
    setError('');
    try {
      await api.post(
        `/api/v1/admin/billing/invoices/${invoiceId}:${action}`,
        orgId,
        {},
      );
      setNotice(
        t(
          action === 'mark-paid' ? 'invoices.markPaidSuccess' : 'invoices.voidSuccess',
          { id: invoiceId },
        ),
      );
      await load(offset);
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : t(action === 'mark-paid' ? 'invoices.markPaidFailed' : 'invoices.voidFailed'),
      );
    }
  };

  const download = async (invoiceId: string) => {
    try {
      const data = await api.get<{ content?: string }>(
        `/api/v1/admin/billing/invoices/${invoiceId}:download`,
        orgId,
      );
      window.alert(data.content || t('common.noContent'));
    } catch (e) {
      setError(e instanceof Error ? e.message : t('invoices.downloadFailed'));
    }
  };

  const openGenerate = () => {
    setError('');
    setGenerateOpen(true);
  };

  return (
    <div className="page">
      <div className="page-header">
        <h1>{t('invoices.title')}</h1>
        <button className="primary" data-testid="invoice-generate-open" onClick={openGenerate}>
          {t('invoices.generate')}
        </button>
      </div>
      <Toast message={notice} onDismiss={() => setNotice('')} testId="invoices-toast" />
      {error && <ErrorBanner message={error} />}
      {invoices.length === 0 ? (
        <div className="empty" data-testid="invoices-empty">{t('invoices.empty')}</div>
      ) : (
        <table className="table" data-testid="invoices-table">
          <thead>
            <tr>
              <th>{t('invoices.colPeriod')}</th>
              <th>{t('invoices.colTotal')}</th>
              <th>{t('invoices.colStatus')}</th>
              <th>{t('invoices.colIssued')}</th>
              <th>{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {invoices.map((inv) => (
              <tr key={inv.invoiceId} data-testid={`invoice-row-${inv.invoiceId}`}>
                <td>{formatTime(inv.periodStart)} – {formatTime(inv.periodEnd)}</td>
                <td>{formatMoney(inv.totalCents)}</td>
                <td>{tEnum('state', inv.status)}</td>
                <td>{formatTime(inv.issuedAt)}</td>
                <td>
                  <button data-testid={`invoice-download-${inv.invoiceId}`} onClick={() => void download(inv.invoiceId)}>
                    {t('invoices.download')}
                  </button>
                  {inv.status === 'issued' && (
                    <>
                      {' '}
                      <button
                        data-testid={`invoice-mark-paid-${inv.invoiceId}`}
                        onClick={() => void invoiceAction(inv.invoiceId, 'mark-paid')}
                      >
                        {t('invoices.markPaid')}
                      </button>{' '}
                      <button
                        data-testid={`invoice-void-${inv.invoiceId}`}
                        onClick={() => void invoiceAction(inv.invoiceId, 'void')}
                      >
                        {t('invoices.void')}
                      </button>
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {total > PAGE_SIZE && (
        <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
      )}
      {generateOpen && (
        <GenerateInvoiceDialog
          orgId={orgId}
          onClose={() => setGenerateOpen(false)}
          onGenerated={(invoiceId) => {
            setGenerateOpen(false);
            setNotice(t('invoices.generateSuccess', { id: invoiceId }));
            void load(0);
            setOffset(0);
          }}
        />
      )}
    </div>
  );
}

// GenerateInvoiceDialog issues the invoice for one UTC calendar month.
function GenerateInvoiceDialog({
  orgId,
  onClose,
  onGenerated,
}: {
  orgId: string;
  onClose: () => void;
  onGenerated: (invoiceId: string) => void;
}) {
  const api = useApi();
  const { t } = useI18n();
  const [organizationId, setOrganizationId] = useState(orgId || '');
  const [month, setMonth] = useState(() => new Date().toISOString().slice(0, 7));
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    if (!organizationId.trim()) {
      setError(t('invoices.organizationRequired'));
      return;
    }
    if (!/^\d{4}-\d{2}$/.test(month)) {
      setError(t('invoices.monthRequired'));
      return;
    }
    const [year, monthIndex] = month.split('-').map(Number);
    // periodStart is the UTC first day of the selected month at 00:00.
    const periodStart = Math.floor(Date.UTC(year, monthIndex - 1, 1) / 1000);
    setBusy(true);
    setError('');
    try {
      const res = await api.post<{ invoice?: Invoice }>(
        '/api/v1/admin/billing/invoices',
        orgId,
        { organizationId: organizationId.trim(), periodStart },
      );
      onGenerated(res.invoice?.invoiceId || organizationId.trim());
    } catch (e) {
      setError(e instanceof Error ? e.message : t('invoices.generateFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog title={t('invoices.generateTitle')} onClose={onClose} testId="generate-invoice-dialog">
      {error && <ErrorBanner message={error} />}
      <label>
        {t('invoices.fieldOrganization')}
        <input
          data-testid="invoice-organization"
          value={organizationId}
          onChange={(e) => setOrganizationId(e.target.value)}
        />
      </label>
      <label>
        {t('invoices.fieldMonth')}
        <input
          type="month"
          data-testid="invoice-month"
          value={month}
          onChange={(e) => setMonth(e.target.value)}
        />
      </label>
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          data-testid="invoice-generate-submit"
          disabled={busy}
          onClick={() => void submit()}
        >
          {busy ? t('common.creating') : t('invoices.generate')}
        </button>
      </div>
    </Dialog>
  );
}
