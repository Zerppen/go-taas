// FaultDetailPage: the admin incident detail (feature #53, design
// §5.2). The incident header, the diagnosis timeline, the root-cause
// evidence, and the recovery-actions card with override/manual controls.

import { useCallback, useEffect, useState } from 'react';
import { BackLink, Dialog, ErrorBanner, StateBadge } from '../components';
import { navigate } from '../router';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { formatTime, type GetIncidentResponse } from '../api';
import SeverityBadge from './faults/SeverityBadge';
import IncidentTimeline from './faults/IncidentTimeline';

export default function FaultDetailPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const id = window.location.pathname.split('/').pop() || '';
  const [data, setData] = useState<GetIncidentResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [showDrain, setShowDrain] = useState(false);
  const [pendingAction, setPendingAction] = useState<'restart' | 'reschedule' | 'override' | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [actionError, setActionError] = useState('');

  const load = useCallback(async () => {
    setError('');
    try {
      const res = await api.get<GetIncidentResponse>(`/api/v1/admin/faults/${id}`, orgId);
      setData(res);
    } catch (e: any) {
      if (e?.code === 10036) setPermissionDenied(true);
      else setError(e?.message || t('fault.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, orgId, id, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const trigger = async (action: string, confirm = false) => {
    setActionError('');
    try {
      await api.post<{ response: { code: number; message: string } }>(
        `/api/v1/admin/faults/${id}:recover`,
        orgId,
        { action, confirm },
      );
      setShowDrain(false);
      void load();
    } catch (e: any) {
      setActionError(e?.message || t('fault.actionFailed'));
    }
  };

  const override = async () => {
    setActionError('');
    try {
      await api.post<{ response: { code: number; message: string } }>(
        `/api/v1/admin/faults/${id}:override`,
        orgId,
        {},
      );
      void load();
    } catch (e: any) {
      setActionError(e?.message || t('fault.actionFailed'));
    }
  };

  const confirmPending = async () => {
    if (!pendingAction) return;
    setSubmitting(true);
    try {
      if (pendingAction === 'override') await override();
      else await trigger(pendingAction);
      setPendingAction(null);
    } finally {
      setSubmitting(false);
    }
  };

  if (permissionDenied) {
    return (
      <div>
        <BackLink to="/admin/faults" label={t('fault.back')} />
        <div className="empty-state" data-testid="fault-permission-denied">
          {t('fault.permissionDenied')}
        </div>
      </div>
    );
  }
  if (loading) return <div className="loading">{t('common.loading')}</div>;
  if (error)
    return (
      <div>
        <BackLink to="/admin/faults" label={t('fault.back')} />
        <ErrorBanner message={error} />
      </div>
    );
  if (!data) return null;

  const inc = data.incident;
  const resolved = inc.status === 'resolved';
  const targetPath =
    inc.targetType === 'service'
      ? `/admin/inference-services/${encodeURIComponent(inc.targetName)}`
      : `/admin/accelerators?search=${encodeURIComponent(inc.targetName)}`;
  const startedSeconds = Number.parseInt(inc.startedAt || '0', 10);
  const endSeconds = inc.resolvedAt
    ? Number.parseInt(inc.resolvedAt, 10)
    : Math.floor(Date.now() / 1000);
  const durationSeconds = Math.max(0, endSeconds - startedSeconds);
  const durationText = formatDuration(durationSeconds);
  const impactKey =
    inc.targetType === 'service'
      ? 'fault.impactService'
      : inc.targetType === 'node'
        ? 'fault.impactNode'
        : 'fault.impactAccelerator';
  const actionImpactKey =
    pendingAction === 'restart'
      ? 'fault.confirmRestartBody'
      : pendingAction === 'reschedule'
        ? 'fault.confirmRescheduleBody'
        : 'fault.confirmOverrideBody';

  const downloadExport = (kind: 'runbook' | 'postmortem') => {
    const lines =
      kind === 'runbook'
        ? [
            `# ${t('fault.exportRunbook')}`,
            '',
            `- ${t('fault.exportIncident')}: ${inc.incidentId}`,
            `- ${t('fault.exportTarget')}: ${inc.targetType}: ${inc.targetName}`,
            `- ${t('fault.exportRootCause')}: ${tEnum('state', inc.rootCause)}`,
            `- ${t('fault.exportStatus')}: ${tEnum('state', inc.status)}`,
            `- ${t('fault.exportStarted')}: ${formatTime(inc.startedAt)}`,
            `- ${t('fault.exportDuration')}: ${durationText}`,
            '',
            `## ${t('fault.exportEvidence')}`,
            `- ${t('fault.evidenceHint')}`,
            '',
            `## ${t('fault.exportRunbookSteps')}`,
            `1. ${t('fault.runbook.verifyScope')}`,
            `2. ${t(`fault.runbook.cause.${inc.rootCause}`)}`,
            `3. ${t('fault.runbook.applyAndRecord')}`,
            `4. ${t('fault.runbook.review')}`,
            '',
            `## ${t('fault.exportTimeline')}`,
            ...(data.steps || []).map(
              (step) => `- ${formatTime(step.createdAt)} · ${step.stepType} · ${step.actor}: ${step.detail}`,
            ),
          ]
        : [JSON.stringify({
            exportedAt: new Date().toISOString(),
            incident: data.incident,
            steps: data.steps,
            actions: data.actions,
          }, null, 2)];
    const content = lines.join('\n');
    const blob = new Blob([content], {
      type: kind === 'runbook' ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8',
    });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `${inc.incidentId}-${kind === 'runbook' ? 'runbook.md' : 'postmortem.json'}`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <div>
      <BackLink to="/admin/faults" label={t('fault.back')} />
      <div className="page-header">
        <div>
          <h1 data-testid="fault-detail-name">{inc.targetType}: {inc.targetName}</h1>
          <div className="subtitle mono">{inc.incidentId}</div>
        </div>
        <div className="toolbar">
          <SeverityBadge severity={inc.severity} />
          <StateBadge state={inc.status} />
          <button
            type="button"
            className="secondary"
            data-testid="fault-export-runbook"
            onClick={() => downloadExport('runbook')}
          >
            {t('fault.exportRunbook')}
          </button>
          <button
            type="button"
            className="secondary"
            data-testid="fault-export-postmortem"
            onClick={() => downloadExport('postmortem')}
          >
            {t('fault.exportPostmortem')}
          </button>
        </div>
      </div>

      {resolved && (
        <div className="success-banner" data-testid="fault-resolved-banner">
          {t('fault.resolvedBanner')}
        </div>
      )}
      {actionError && <ErrorBanner message={actionError} />}

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('fault.overview')}</h3>
        <div className="detail-grid">
          <div className="detail-item">
            <div className="label">{t('fault.rootCause')}</div>
            <div className="value"><span className="badge">{inc.rootCause}</span></div>
          </div>
          <div className="detail-item">
            <div className="label">{t('fault.target')}</div>
            <div className="value">
              <a
                href={targetPath}
                data-testid="fault-target-link"
                onClick={(e) => {
                  e.preventDefault();
                  navigate(targetPath);
                }}
              >
                {inc.targetType}: {inc.targetName}
              </a>
            </div>
          </div>
          <div className="detail-item">
            <div className="label">{t('fault.started')}</div>
            <div className="value">{formatTime(inc.startedAt)}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('fault.autoRecovered')}</div>
            <div className="value">{inc.autoRecovered ? '✓' : '—'}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('fault.duration')}</div>
            <div className="value" data-testid="fault-duration">{durationText}</div>
          </div>
          <div className="detail-item">
            <div className="label">{t('fault.impact')}</div>
            <div className="value" data-testid="fault-impact">{t(impactKey)}</div>
          </div>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }} data-testid="fault-evidence">
        <h3 style={{ marginTop: 0 }}>{t('fault.evidence')}</h3>
        <p className="muted">{t('fault.evidenceHint')}</p>
        <div className="toolbar">
          {inc.targetType === 'service' && (
            <>
              <button
                className="secondary"
                data-testid="fault-evidence-logs"
                onClick={() => navigate(`/admin/services/${encodeURIComponent(inc.targetName)}/logs`)}
              >
                {t('fault.evidenceLogs')}
              </button>
              <button
                className="secondary"
                data-testid="fault-evidence-metrics"
                onClick={() => navigate(`/admin/services/${encodeURIComponent(inc.targetName)}/metrics`)}
              >
                {t('fault.evidenceMetrics')}
              </button>
            </>
          )}
          {inc.targetType !== 'service' && (
            <button
              className="secondary"
              data-testid="fault-evidence-accelerator"
              onClick={() => navigate(targetPath)}
            >
              {t('fault.evidenceAccelerator')}
            </button>
          )}
          <button className="secondary" data-testid="fault-evidence-traces" onClick={() => navigate('/admin/traces')}>
            {t('fault.evidenceTraces')}
          </button>
          <button className="secondary" data-testid="fault-evidence-changes" onClick={() => navigate('/admin/deployments')}>
            {t('fault.evidenceChanges')}
          </button>
          <button className="secondary" data-testid="fault-evidence-audit" onClick={() => navigate('/admin/audit-logs')}>
            {t('fault.evidenceAudit')}
          </button>
        </div>
      </div>

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('fault.timeline')}</h3>
        <IncidentTimeline steps={data.steps} />
      </div>

      {!resolved && (
        <div className="panel" style={{ marginBottom: 16 }}>
          <h3 style={{ marginTop: 0 }}>{t('fault.recoveryActions')}</h3>
          <div className="deploy-actions">
            <button className="secondary" data-testid="fault-action-restart" onClick={() => setPendingAction('restart')}>
              {t('fault.restart')}
            </button>
            <button className="secondary" data-testid="fault-action-reschedule" onClick={() => setPendingAction('reschedule')}>
              {t('fault.reschedule')}
            </button>
            <button className="danger" data-testid="fault-action-drain" onClick={() => setShowDrain(true)}>
              {t('fault.drain')}
            </button>
            <button className="secondary" data-testid="fault-action-override" onClick={() => setPendingAction('override')}>
              {t('fault.override')}
            </button>
          </div>
          <p className="muted">{t('fault.actionsHint')}</p>
        </div>
      )}

      {pendingAction && (
        <Dialog
          title={t(`fault.confirm${pendingAction === 'restart' ? 'Restart' : pendingAction === 'reschedule' ? 'Reschedule' : 'Override'}Title`)}
          onClose={() => (submitting ? undefined : setPendingAction(null))}
          testId="fault-action-confirm-dialog"
        >
          <p data-testid="fault-action-impact">
            {t(actionImpactKey, { target: inc.targetName })}
          </p>
          <p className="muted">{t(impactKey)}</p>
          <div className="dialog-actions">
            <button className="secondary" disabled={submitting} onClick={() => setPendingAction(null)}>
              {t('common.cancel')}
            </button>
            <button
              className={pendingAction === 'override' ? 'secondary' : 'danger'}
              data-testid="fault-action-confirm"
              disabled={submitting}
              onClick={() => void confirmPending()}
            >
              {t(submitting ? 'common.saving' : 'fault.confirmAction')}
            </button>
          </div>
        </Dialog>
      )}

      {showDrain && (
        <Dialog title={t('fault.drain')} onClose={() => setShowDrain(false)} testId="fault-drain-dialog">
          <p>{t('fault.drainConfirm')}</p>
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setShowDrain(false)}>
              {t('common.cancel')}
            </button>
            <button className="danger" data-testid="fault-drain-confirm" onClick={() => trigger('drain', true)}>
              {t('fault.drain')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}

function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}
