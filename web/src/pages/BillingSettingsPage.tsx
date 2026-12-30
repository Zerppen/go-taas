// Platform billing settings: the default billing mode every newly created
// organization's account starts in. It is a platform-admin page under the
// Platform navigation category.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner } from '../components';

interface ResponseEnvelope {
  code: number;
  message: string;
}

interface BillingSettings {
  defaultBillingMode?: string;
  billingCurrency?: string;
  updatedBy?: string;
  updatedAt?: string;
}

interface SettingsResponse extends ResponseEnvelope, BillingSettings {
  response: ResponseEnvelope;
}

const MODES = ['prepaid', 'postpaid'];

export default function BillingSettingsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState('');
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [mode, setMode] = useState('prepaid');
  const [currency, setCurrency] = useState('');
  const [updatedBy, setUpdatedBy] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.get<SettingsResponse>('/api/v1/admin/platform-billing-settings', orgId);
      setMode(data.defaultBillingMode || 'prepaid');
      setCurrency(data.billingCurrency || '');
      setUpdatedBy(data.updatedBy || '');
      setPermissionDenied(false);
    } catch (e) {
      const code = (e as { code?: number } | undefined)?.code;
      if (code === 10036 || code === 10038) {
        setPermissionDenied(true);
      } else {
        setError(e instanceof Error ? e.message : t('billingSettings.loadFailed'));
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    setSaving(true);
    setError('');
    setSaved('');
    try {
      const data = await api.put<SettingsResponse>(
        '/api/v1/admin/platform-billing-settings',
        orgId,
        { defaultBillingMode: mode },
      );
      setMode(data.defaultBillingMode || mode);
      setCurrency(data.billingCurrency || currency);
      setUpdatedBy(data.updatedBy || '');
      setSaved(t('billingSettings.saved'));
    } catch (e) {
      setError(e instanceof Error ? e.message : t('billingSettings.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  if (permissionDenied) {
    return (
      <div className="page">
        <div className="page-header">
          <h1>{t('billingSettings.title')}</h1>
        </div>
        <div className="empty" data-testid="billing-settings-permission-denied">
          {t('billingSettings.permissionDenied')}
        </div>
      </div>
    );
  }

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>{t('billingSettings.title')}</h1>
          <div className="subtitle">{t('billingSettings.subtitle')}</div>
        </div>
        <button
          className="secondary"
          data-testid="billing-settings-reload"
          disabled={loading}
          onClick={() => void load()}
        >
          {t('common.retry')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {saved && (
        <div className="success-banner" data-testid="billing-settings-saved">
          {saved}
        </div>
      )}

      <section className="panel" data-testid="billing-settings-panel">
        <h2>{t('billingSettings.sectionTitle')}</h2>
        <p className="hint" style={{ marginTop: 0 }}>
          {t('billingSettings.body')}
        </p>
        <div className="form-row">
          <label htmlFor="billing-default-mode">{t('billingSettings.modeLabel')}</label>
          <select
            id="billing-default-mode"
            data-testid="billing-default-mode"
            value={mode}
            disabled={loading || saving}
            onChange={(e) => setMode(e.target.value)}
          >
            {MODES.map((m) => (
              <option key={m} value={m}>
                {t(`billingSettings.mode.${m}`)}
              </option>
            ))}
          </select>
          <div className="hint">{t('billingSettings.modeHint')}</div>
        </div>
        <div className="kv-grid settings-summary">
          <div>
            <span className="kv-label">{t('billingSettings.currencyLabel')}</span>
            <span className="kv-value-row">
              <span className="mono">{currency || '—'}</span>
              <a
                className="inline-link"
                href="/admin/display-settings"
                onClick={(e) => {
                  e.preventDefault();
                  navigate('/admin/display-settings');
                }}
              >
                {t('billingSettings.changeCurrency')}
              </a>
            </span>
          </div>
          <div>
            <span className="kv-label">{t('billingSettings.updatedByLabel')}</span>
            <span>{updatedBy || '—'}</span>
          </div>
        </div>
        <button className="billing-settings-save" data-testid="billing-settings-save" disabled={loading || saving} onClick={() => void save()}>
          {saving ? t('common.saving') : t('common.save')}
        </button>
      </section>
    </div>
  );
}
