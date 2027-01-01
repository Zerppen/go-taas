// OrgSettingsPage is the organization console's metadata page: the org
// admin reads and edits the active organization's display name and
// description (requirement 3, "modify organization metadata").

import { useCallback, useEffect, useState } from 'react';
import { api, ApiError, type OrganizationSummary } from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { FieldLabel, FormLegend, RequiredStatus } from '../components/FormField';
import { ErrorBanner, PermissionDenied } from '../components';
import { useAdminScope } from '../admin-scope';

interface GetOrgResponse {
  response: { code: number; message: string };
  organization: OrganizationSummary;
}

export default function OrgSettingsPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const { scope, loading: scopeLoading } = useAdminScope();
  // Only the organization owner edits metadata in the tenant console. The
  // navigation already hides this entry for administrators; a direct URL
  // must be closed too. The platform console keeps its own override.
  const denied =
    scope?.scopeType === 'project' ||
    (scope?.scopeType === 'organization' && scope.role !== 'owner');
  const [displayName, setDisplayName] = useState('');
  const [description, setDescription] = useState('');
  const [state, setState] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [info, setInfo] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await api.get<GetOrgResponse>(
        `/api/v1/admin/tenancy/organizations/${orgId}`,
        orgId,
      );
      setDisplayName(data.organization?.displayName || '');
      setDescription(data.organization?.description || '');
      setState(data.organization?.state || '');
    } catch (e) {
      setError(e instanceof Error ? e.message : t('orgSettings.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, orgId, t]);

  useEffect(() => {
    if (scopeLoading || denied) return;
    void load();
  }, [denied, load, scopeLoading]);

  const save = async () => {
    setSaving(true);
    setError('');
    setInfo('');
    try {
      await api.patch(`/api/v1/admin/tenancy/organizations/${orgId}`, orgId, {
        displayName: displayName.trim(),
        description: description.trim(),
      });
      setInfo(t('orgSettings.saved'));
      await load();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t('orgSettings.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  if (denied) {
    return <PermissionDenied title={t('orgSettings.title')} testId="org-settings-page" />;
  }

  return (
    <div className="page" data-testid="org-settings-page">
      <h1>{t('orgSettings.title')}</h1>
      <div className="subtitle mono">{orgId}</div>
      {error && <ErrorBanner message={error} />}
      {info && <div className="success" data-testid="org-settings-info">{info}</div>}

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : (
          <>
            <FormLegend testId="org-settings-legend" />
            <div className="form-grid">
              <div className="form-field">
                <FieldLabel
                  htmlFor="org-settings-name"
                  text={t('orgSettings.displayName')}
                  requirement="required"
                />
                <input
                  id="org-settings-name"
                  data-testid="org-settings-name"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                />
              </div>
              <div className="form-field full">
                <FieldLabel
                  htmlFor="org-settings-description"
                  text={t('orgSettings.description')}
                  requirement="optional"
                />
                <input
                  id="org-settings-description"
                  data-testid="org-settings-description"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </div>
              <div className="form-field">
                <FieldLabel text={t('orgSettings.state')} requirement="defaulted" flag={state} />
                <input value={state} disabled readOnly />
              </div>
            </div>
          </>
        )}
        <div className="deploy-actions">
          <RequiredStatus missing={displayName.trim() ? [] : [t('orgSettings.displayName')]} />
          <button
            data-testid="org-settings-save"
            disabled={saving || loading || !displayName.trim()}
            onClick={() => void save()}
          >
            {saving ? t('common.saving') : t('common.save')}
          </button>
        </div>
      </div>
    </div>
  );
}
