package tenancy

import (
	"context"
	"time"

	tenancyv1 "github.com/go-taas/go-taas/proto/taas/tenancy/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/services/audit"
)

// GetProjectQuota returns a project's quotas. Requires project admin or
// org admin/owner.
func (s *Service) GetProjectQuota(ctx context.Context, req *tenancyv1.GetProjectQuotaRequest) (*tenancyv1.GetProjectQuotaResponse, error) {
	projectID := req.GetProjectId()
	if err := s.ensureProjectAdmin(ctx, projectID); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	p, err := repo.FindProject(ctx, projectID)
	if isRecordNotFound(err) {
		return nil, apierrors.New(apierrors.CodeProjectNotFound)
	}
	if err != nil {
		return nil, err
	}
	quota := summarizeProjectQuota(p, s.userLabel(ctx, p.QuotaUpdatedBy))
	s.attachProjectSpend(ctx, quota)
	return &tenancyv1.GetProjectQuotaResponse{Response: okResponse(), Quota: quota}, nil
}

// UpdateProjectQuota updates a project's quotas. Requires project admin
// or org admin/owner. A nil field is left unchanged.
func (s *Service) UpdateProjectQuota(ctx context.Context, req *tenancyv1.UpdateProjectQuotaRequest) (*tenancyv1.UpdateProjectQuotaResponse, error) {
	projectID := req.GetProjectId()
	if err := s.ensureProjectAdmin(ctx, projectID); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	p, err := repo.FindProject(ctx, projectID)
	if isRecordNotFound(err) {
		return nil, apierrors.New(apierrors.CodeProjectNotFound)
	}
	if err != nil {
		return nil, err
	}
	if v, ok, err := validateOptionalQuota("max_concurrent_requests", req.MaxConcurrentRequests); err != nil {
		return nil, err
	} else if ok {
		p.MaxConcurrentRequests = v
	}
	if v, ok, err := validateOptionalQuota("max_batch_jobs_per_day", req.MaxBatchJobsPerDay); err != nil {
		return nil, err
	} else if ok {
		p.MaxBatchJobsPerDay = v
	}
	if v, ok, err := validateOptionalQuota("max_output_tokens_per_request", req.MaxOutputTokensPerRequest); err != nil {
		return nil, err
	} else if ok {
		p.MaxOutputTokensPerRequest = v
	}
	if v, ok, err := validateOptionalQuota("max_tokens_per_minute", req.MaxTokensPerMinute); err != nil {
		return nil, err
	} else if ok {
		p.MaxTokensPerMinute = v
	}
	if v, ok, err := validateOptionalQuota("max_input_tokens", req.MaxInputTokens); err != nil {
		return nil, err
	} else if ok {
		p.MaxInputTokens = v
	}
	if v, ok, err := validateOptionalQuota("monthly_spend_limit_cents", req.MonthlySpendLimitCents); err != nil {
		return nil, err
	} else if ok {
		p.MonthlySpendLimitCents = v
	}
	actor, err := s.sessionUserID(ctx)
	if err != nil {
		return nil, err
	}
	p.QuotaUpdatedBy = actor
	p.QuotaUpdatedAt = time.Now().UTC()
	if err := repo.UpdateProjectQuotas(ctx, p); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: p.OrganizationID,
		ActorUserID:    p.QuotaUpdatedBy,
		ActorType:      "user",
		Action:         "project.quota_update",
		ResourceType:   "project",
		ResourceID:     p.ID,
		Result:         "success",
	})
	return &tenancyv1.UpdateProjectQuotaResponse{
		Response: okResponse(),
		Quota:    s.projectQuotaWithSpend(ctx, p, s.userLabel(ctx, p.QuotaUpdatedBy)),
	}, nil
}

// summarizeProjectQuota maps a project row to the quota message.
// updatedByName is the resolved editor label.
func summarizeProjectQuota(p *Project, updatedByName string) *tenancyv1.ProjectQuota {
	q := &tenancyv1.ProjectQuota{
		ProjectId:                 p.ID,
		OrganizationId:            p.OrganizationID,
		ProjectName:               p.DisplayName,
		MaxConcurrentRequests:     p.MaxConcurrentRequests,
		MaxBatchJobsPerDay:        p.MaxBatchJobsPerDay,
		MaxOutputTokensPerRequest: p.MaxOutputTokensPerRequest,
		MaxTokensPerMinute:        p.MaxTokensPerMinute,
		MaxInputTokens:            p.MaxInputTokens,
		MonthlySpendLimitCents:    p.MonthlySpendLimitCents,
		UpdatedBy:                 p.QuotaUpdatedBy,
		UpdatedByDisplayName:      updatedByName,
	}
	if !p.QuotaUpdatedAt.IsZero() {
		q.UpdatedAt = p.QuotaUpdatedAt.Unix()
	}
	return q
}

// attachProjectSpend fills a project quota with its cycle spend and remaining
// budget. A nil quota is a no-op.
func (s *Service) attachProjectSpend(ctx context.Context, q *tenancyv1.ProjectQuota) {
	if q == nil {
		return
	}
	spent := s.spentCents(ctx, q.GetOrganizationId(), q.GetProjectId(), "")
	q.SpentThisCycleCents = spent
	q.RemainingCents = remainingCents(q.GetMonthlySpendLimitCents(), spent)
}

// projectQuotaWithSpend returns a project's quota with its spend attached. It
// is the shared shape of every response that reports a project budget.
func (s *Service) projectQuotaWithSpend(ctx context.Context, p *Project, updatedByName string) *tenancyv1.ProjectQuota {
	q := summarizeProjectQuota(p, updatedByName)
	s.attachProjectSpend(ctx, q)
	return q
}
