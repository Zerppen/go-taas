// RecommendationDrawer renders the full recommendation detail
// (feature #50, design D8): the What (suggestion), the Why (inputs
// table), the arithmetic line, the R1 alternatives with prices, the
// one-click acting link and the dismiss/restore controls. It also shows
// the estimate's savings basis, beneficiary, explicit assumptions, and
// the per-card arithmetic so an aggregate saving is not mistaken for a
// guaranteed or additive one.

import { useMemo } from 'react';
import { formatTime } from '../../api';
import { navigate } from '../../router';
import { useI18n } from '../../i18n';
import type { OptimizationRecommendation } from '../../api';
import { formatMajor } from '../../display';

// INPUT_LABEL_KEYS maps the rule-specific inputs keys to i18n labels; the
// values render as readable text (objects as JSON, per-card rows as a
// list).
const INPUT_LABEL_KEYS: Record<string, string> = {
  window_days: 'optimization.inputs.windowDays',
  requests: 'optimization.inputs.requests',
  prompt_tokens: 'optimization.inputs.promptTokens',
  completion_tokens: 'optimization.inputs.completionTokens',
  spend: 'optimization.inputs.spend',
  window_spend: 'optimization.inputs.windowSpend',
  current_monthly_cost: 'optimization.inputs.currentMonthlyCost',
  candidate_monthly_cost: 'optimization.inputs.candidateMonthlyCost',
  monthly_infrastructure_cost: 'optimization.inputs.monthlyInfrastructureCost',
  offline_ratio: 'optimization.inputs.offlineRatio',
  large_prompt_ratio: 'optimization.inputs.largePromptRatio',
  batch_discount: 'optimization.inputs.batchDiscount',
  replicas: 'optimization.inputs.replicas',
  hourly_cost: 'optimization.inputs.hourlyCost',
  idle_requests_per_day: 'optimization.inputs.idleRequestsPerDay',
  idle_window_days: 'optimization.inputs.idleWindowDays',
  accelerator_type: 'optimization.inputs.acceleratorType',
  cache_hit_rate: 'optimization.inputs.cacheHitRate',
  assumed_hit_rate: 'optimization.inputs.assumedHitRate',
  cached_tokens: 'optimization.inputs.cachedTokens',
  model_a: 'optimization.inputs.modelA',
  model_b: 'optimization.inputs.modelB',
  model_a_context_length: 'optimization.inputs.modelAContextLength',
  model_b_context_length: 'optimization.inputs.modelBContextLength',
  model_b_grant: 'optimization.inputs.modelBGrant',
  compatibility_checked: 'optimization.inputs.compatibilityChecked',
  service_id: 'optimization.inputs.serviceId',
  service_name: 'optimization.inputs.serviceName',
};

// PER_CARD_LABEL_KEYS labels the per_card row fields.
const PER_CARD_LABEL_KEYS: Record<string, string> = {
  card: 'optimization.inputs.card',
  requests: 'optimization.inputs.requests',
  prompt_tokens: 'optimization.inputs.promptTokens',
  completion_tokens: 'optimization.inputs.completionTokens',
  current_monthly_cost: 'optimization.inputs.currentMonthlyCost',
  candidate_monthly_cost: 'optimization.inputs.candidateMonthlyCost',
  candidate_input_price_per_million: 'optimization.inputs.candidateInputPrice',
  candidate_output_price_per_million: 'optimization.inputs.candidateOutputPrice',
  input_price_per_million: 'optimization.inputs.inputPrice',
  cached_price_per_million: 'optimization.inputs.cachedPrice',
  cached_tokens: 'optimization.inputs.cachedTokens',
  assumed_cached_tokens: 'optimization.inputs.assumedCachedTokens',
  spend: 'optimization.inputs.spend',
  candidate_spend: 'optimization.inputs.candidateSpend',
  saving: 'optimization.inputs.saving',
};

const KNOWN_BASIS = new Set([
  'billable_spend',
  'batch_discount',
  'idle_infrastructure_cost',
  'assumed_cache_discount',
]);

function textValue(value: unknown): string {
  if (value === null || value === undefined) return '—';
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

export default function RecommendationDrawer({
  rec,
  onClose,
  onDismiss,
  onRestore,
}: {
  rec: OptimizationRecommendation;
  onClose: () => void;
  onDismiss: (rec: OptimizationRecommendation) => void;
  onRestore: (rec: OptimizationRecommendation) => void;
}) {
  const { t } = useI18n();

  // Parse the rule-specific inputs object for the Why table.
  const inputs = useMemo<Record<string, unknown>>(() => {
    try {
      return rec.inputsJson ? (JSON.parse(rec.inputsJson) as Record<string, unknown>) : {};
    } catch {
      return {};
    }
  }, [rec.inputsJson]);

  const perCard = Array.isArray(inputs.per_card)
    ? (inputs.per_card.filter((v) => v && typeof v === 'object') as Array<Record<string, unknown>>)
    : [];
  const scalarInputs = Object.entries(inputs).filter(([k]) => k !== 'per_card');

  const acting = rec.actingPage;
  const basisLabel = rec.savingsBasis
    ? KNOWN_BASIS.has(rec.savingsBasis)
      ? t(`optimization.basis.${rec.savingsBasis}`)
      : rec.savingsBasis
    : '—';
  const beneficiaryLabel =
    rec.beneficiary === 'customer' || rec.beneficiary === 'platform'
      ? t(`optimization.beneficiary.${rec.beneficiary}`)
      : rec.beneficiary || '—';

  return (
    <div className="dialog-backdrop" data-testid="optimization-drawer-backdrop">
      <div className="dialog drawer" data-testid="optimization-drawer">
        <div className="page-header">
          <div>
            <h2>
              <span className={`badge rule-${rec.rule}`}>{t(`optimization.rule.${rec.rule}`)}</span>{' '}
              {rec.targetDisplay}
            </h2>
          </div>
          <button className="secondary" onClick={onClose} data-testid="optimization-drawer-close">
            {t('common.close')}
          </button>
        </div>

        {/* What */}
        <h3>{t('optimization.what')}</h3>
        <p data-testid="optimization-drawer-what">{rec.suggestion}</p>
        <p className="card-value">
          ≈ {formatMajor(rec.estimatedMonthlySaving)} / {t('optimization.month')}
        </p>
        <p className="card-note" data-testid="optimization-drawer-basis">
          {t('optimization.savingsBasis')}: {basisLabel} · {t('optimization.beneficiary')}: {beneficiaryLabel}
        </p>

        {/* Why — the rule inputs */}
        <h3>{t('optimization.why')}</h3>
        <table className="data" data-testid="optimization-drawer-inputs">
          <tbody>
            {scalarInputs.map(([k, v]) => (
              <tr key={k}>
                <td>{INPUT_LABEL_KEYS[k] ? t(INPUT_LABEL_KEYS[k]) : k}</td>
                <td className="mono">{textValue(v)}</td>
              </tr>
            ))}
          </tbody>
        </table>

        {/* Per-card arithmetic: the aggregate saving is the sum of these
            rows, which are the authoritative detail. */}
        {perCard.length > 0 && (
          <>
            <h3>{t('optimization.perCardTitle')}</h3>
            <div data-testid="optimization-drawer-per-card">
              {perCard.map((row, idx) => (
                <div className="per-card-row" key={`${String(row.card ?? idx)}-${idx}`}>
                  <strong className="mono">{String(row.card ?? `#${idx + 1}`)}</strong>
                  <table className="data">
                    <tbody>
                      {Object.entries(row)
                        .filter(([k]) => k !== 'card')
                        .map(([k, v]) => (
                          <tr key={k}>
                            <td>{PER_CARD_LABEL_KEYS[k] ? t(PER_CARD_LABEL_KEYS[k]) : k}</td>
                            <td className="mono">{textValue(v)}</td>
                          </tr>
                        ))}
                    </tbody>
                  </table>
                </div>
              ))}
            </div>
          </>
        )}

        {/* Explicit estimator assumptions / limits */}
        {(rec.assumptions || []).length > 0 && (
          <>
            <h3>{t('optimization.assumptionsTitle')}</h3>
            <ul className="muted" data-testid="optimization-drawer-assumptions">
              {rec.assumptions.map((a) => (
                <li key={a}>{a}</li>
              ))}
            </ul>
          </>
        )}

        {/* The arithmetic line */}
        <h3>{t('optimization.arithmeticTitle')}</h3>
        <p className="mono" data-testid="optimization-drawer-arithmetic">
          {rec.arithmetic}
        </p>

        {/* R1 alternatives */}
        {(rec.alternatives || []).length > 0 && (
          <>
            <h3>{t('optimization.alternativesTitle')}</h3>
            <table className="data" data-testid="optimization-drawer-alternatives">
              <thead>
                <tr>
                  <th>{t('optimization.colAlternativeModel')}</th>
                  <th>{t('optimization.colAlternativeSaving')}</th>
                  <th>{t('optimization.colAlternativeInputPrice')}</th>
                  <th>{t('optimization.colAlternativeOutputPrice')}</th>
                </tr>
              </thead>
              <tbody>
                {rec.alternatives.map((alt) => (
                  <tr key={alt.modelId}>
                    <td className="mono">{alt.modelName}</td>
                    <td>
                      {formatMajor(alt.estimatedMonthlySaving)}
                    </td>
                    <td className="mono">{alt.inputPricePerMillion}</td>
                    <td className="mono">{alt.outputPricePerMillion}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}

        {/* The acting link */}
        {acting && acting.route && (
          <>
            <h3>{t('optimization.actTitle')}</h3>
            <button
              data-testid="optimization-drawer-acting-link"
              onClick={() => {
                onClose();
                navigate(acting.route);
              }}
            >
              {acting.label} →
            </button>
          </>
        )}

        {/* Dismiss / restore */}
        <div className="filter-bar">
          {rec.status === 'dismissed' ? (
            <button
              className="secondary"
              data-testid={`optimization-restore-${rec.recommendationId}`}
              onClick={() => onRestore(rec)}
            >
              {t('optimization.restore')}
            </button>
          ) : (
            <button
              className="secondary"
              data-testid={`optimization-dismiss-open-${rec.recommendationId}`}
              onClick={() => onDismiss(rec)}
            >
              {t('optimization.dismiss')}
            </button>
          )}
        </div>
        <p className="muted" data-testid="optimization-drawer-last-computed">
          {t('optimization.lastComputed')} {formatTime(rec.lastComputedAt)}
        </p>
      </div>
    </div>
  );
}
