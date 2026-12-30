// Shared time-range controls for the observability workspace. The selected
// range lives in the URL (see useOpsRange), so refresh, sharing and
// back/forward restore the same window.

import { OPS_RANGE_PRESETS } from '../ops';
import { useI18n } from '../i18n';
import type { ReactNode } from 'react';

export default function OpsRangeControls({
  preset,
  since,
  until,
  labelPrefix,
  testIdPrefix,
  testId,
  onPreset,
  onCustom,
  showCustom = true,
  children,
}: {
  preset: string;
  since: string;
  until: string;
  labelPrefix: string;
  testIdPrefix: string;
  testId: string;
  onPreset: (preset: string) => void;
  onCustom: (since: string, until: string) => void;
  showCustom?: boolean;
  children?: ReactNode;
}) {
  const { t } = useI18n();
  return (
    <div className="toolbar" style={{ marginBottom: 14 }} data-testid={testId}>
      {OPS_RANGE_PRESETS.filter((p) => showCustom || p.id !== 'custom').map((p) => (
        <button
          key={p.id}
          className={preset === p.id ? '' : 'secondary'}
          data-testid={`${testIdPrefix}-range-${p.id}`}
          onClick={() => onPreset(p.id)}
        >
          {t(`${labelPrefix}.${p.id === 'custom' ? 'customRange' : `range${p.id}`}`)}
        </button>
      ))}
      {showCustom && preset === 'custom' && (
        <>
          <input
            type="datetime-local"
            aria-label={t('ops.rangeSince')}
            data-testid={`${testIdPrefix}-custom-since`}
            value={since}
            onChange={(e) => onCustom(e.target.value, until)}
          />
          <input
            type="datetime-local"
            aria-label={t('ops.rangeUntil')}
            data-testid={`${testIdPrefix}-custom-until`}
            value={until}
            onChange={(e) => onCustom(since, e.target.value)}
          />
        </>
      )}
      {children}
    </div>
  );
}
