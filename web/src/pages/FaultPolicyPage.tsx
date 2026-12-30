// FaultPolicyPage: the admin auto-recovery policy page (feature #53,
// design §5.3). Per-category toggles for auto-restart and
// auto-reschedule, plus the always-on drain-confirm flag.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { BackLink, Dialog, ErrorBanner } from '../components';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { formatTime, type AutoRecoveryPolicy, type GetAutoRecoveryPolicyResponse } from '../api';

const ROOT_CAUSES = [
  'service_crash_loop',
  'node_not_ready',
  'accelerator_device_plugin',
  'oom',
  'image_pull_failure',
];

export default function FaultPolicyPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const [policy, setPolicy] = useState<AutoRecoveryPolicy | null>(null);
  const [draft, setDraft] = useState<AutoRecoveryPolicy | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [lastChange, setLastChange] = useState<{
    at: string;
    actor: string;
  } | null>(null);

  const load = useCallback(async () => {
    setError('');
    try {
      const [res, audit] = await Promise.all([
        api.get<GetAutoRecoveryPolicyResponse>('/api/v1/admin/faults/policy', orgId),
        api
          .get<{
            auditEvents?: {
              createdAt: string;
              actorDisplayName?: string;
              actorUsername?: string;
              actorUserId?: string;
            }[];
          }>(
            '/api/v1/admin/audit/events?resourceType=fault_policy&page.limit=1&page.offset=0',
            orgId,
          )
          .catch(() => ({ auditEvents: [] })),
      ]);
      setPolicy(res.policy);
      setDraft(res.policy);
      const latest = audit.auditEvents?.[0];
      setLastChange(
        latest
          ? {
              at: latest.createdAt,
              actor: latest.actorDisplayName || latest.actorUsername || latest.actorUserId || '',
            }
          : null,
      );
    } catch (e: any) {
      if (e?.code === 10036) setPermissionDenied(true);
      else setError(e?.message || t('fault.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const dirty = useMemo(() => {
    if (!policy || !draft) return false;
    return JSON.stringify(policy) !== JSON.stringify(draft);
  }, [policy, draft]);

  const save = async () => {
    if (!draft) return;
    setError('');
    setSaving(true);
    try {
      const res = await api.patch<GetAutoRecoveryPolicyResponse>('/api/v1/admin/faults/policy', orgId, {
        autoRestart: draft.autoRestart,
        autoReschedule: draft.autoReschedule,
      });
      setPolicy(res.policy);
      setDraft(res.policy);
      setConfirmOpen(false);
      setLastChange({ at: new Date().toISOString(), actor: '' });
      void load();
    } catch (e: any) {
      setError(e?.message || t('fault.updateFailed'));
    } finally {
      setSaving(false);
    }
  };

  const toggle = (kind: 'autoRestart' | 'autoReschedule', cause: string, checked: boolean) => {
    setDraft((current) =>
      current ? { ...current, [kind]: { ...current[kind], [cause]: checked } } : current,
    );
  };

  if (permissionDenied) {
    return (
      <div>
        <div className="page-header">
          <h1>{t('fault.policyTitle')}</h1>
        </div>
        <div className="empty-state" data-testid="fault-permission-denied">
          {t('fault.permissionDenied')}
        </div>
      </div>
    );
  }
  if (loading) return <div className="loading">{t('common.loading')}</div>;
  if (!policy || !draft) return null;

  const changed = [
    ...ROOT_CAUSES.flatMap((cause) => {
      const rows: string[] = [];
      if (!!policy.autoRestart[cause] !== !!draft.autoRestart[cause]) {
        rows.push(`${t('fault.autoRestart')} · ${tEnum('state', cause)}`);
      }
      if (!!policy.autoReschedule[cause] !== !!draft.autoReschedule[cause]) {
        rows.push(`${t('fault.autoReschedule')} · ${tEnum('state', cause)}`);
      }
      return rows;
    }),
  ];

  return (
    <div>
      <BackLink to="/admin/faults" label={t('fault.back')} />
      <div className="page-header">
        <div>
          <h1>{t('fault.policyTitle')}</h1>
          <div className="subtitle">{t('fault.policySubtitle')}</div>
        </div>
        <div className="toolbar">
          <button
            className="secondary"
            data-testid="fault-policy-audit-link"
            onClick={() => navigate('/admin/audit-logs?resourceType=fault_policy')}
          >
            {t('fault.policyAudit')}
          </button>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      <div className="detail-grid" data-testid="fault-policy-meta" style={{ marginBottom: 16 }}>
        <div className="detail-item">
          <div className="label">{t('fault.policyLastChanged')}</div>
          <div className="value">
            {lastChange
              ? `${formatTime(lastChange.at)}${lastChange.actor ? ` · ${lastChange.actor}` : ''}`
              : t('fault.policyNoChanges')}
          </div>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('fault.autoRestart')}</h3>
        {ROOT_CAUSES.map((cause) => (
          <div key={cause} className="policy-row" data-testid={`fault-policy-restart-${cause}`} style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 8 }}>
            <span style={{ flex: 1 }}>{tEnum('state', cause)}</span>
            <input
              type="checkbox"
              data-testid={`fault-policy-restart-toggle-${cause}`}
              checked={!!draft.autoRestart[cause]}
              onChange={(e) => toggle('autoRestart', cause, e.target.checked)}
            />
          </div>
        ))}
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('fault.autoReschedule')}</h3>
        {ROOT_CAUSES.map((cause) => (
          <div key={cause} className="policy-row" data-testid={`fault-policy-reschedule-${cause}`} style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 8 }}>
            <span style={{ flex: 1 }}>{tEnum('state', cause)}</span>
            <input
              type="checkbox"
              data-testid={`fault-policy-reschedule-toggle-${cause}`}
              checked={!!draft.autoReschedule[cause]}
              onChange={(e) => toggle('autoReschedule', cause, e.target.checked)}
            />
          </div>
        ))}
      </div>

      <div className="panel">
        <div className="policy-row" data-testid="fault-policy-drain-confirm" style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <span style={{ flex: 1 }}>
            {t('fault.drainAlwaysConfirm')}
            <span className="muted"> · {t('fault.drainAlwaysConfirmEnforced')}</span>
          </span>
          <span className="badge active">{t('common.enabled')}</span>
        </div>
      </div>

      <div className="toolbar" style={{ marginTop: 16 }} data-testid="fault-policy-actions">
        <span className="muted">{dirty ? t('fault.policyUnsaved') : t('fault.policySaved')}</span>
        <button
          className="secondary"
          data-testid="fault-policy-discard"
          disabled={!dirty || saving}
          onClick={() => setDraft(policy)}
        >
          {t('fault.policyDiscard')}
        </button>
        <button
          className="primary"
          data-testid="fault-policy-save"
          disabled={!dirty || saving}
          onClick={() => setConfirmOpen(true)}
        >
          {saving ? t('common.saving') : t('common.save')}
        </button>
      </div>

      {confirmOpen && (
        <Dialog
          title={t('fault.policyConfirmTitle')}
          onClose={() => setConfirmOpen(false)}
          testId="fault-policy-confirm-dialog"
        >
          <p>{t('fault.policyConfirmBody', { count: changed.length })}</p>
          <ul>
            {changed.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setConfirmOpen(false)}>
              {t('common.cancel')}
            </button>
            <button
              className="primary"
              data-testid="fault-policy-confirm-save"
              disabled={saving}
              onClick={() => void save()}
            >
              {t('fault.policyConfirmApply')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
