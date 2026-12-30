package optimization

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/config"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/server"
	"github.com/go-taas/go-taas/services/audit"

	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"
	optimizationv1 "github.com/go-taas/go-taas/proto/taas/optimization/v1"
)

// ServiceName is the service registration name.
const ServiceName = "optimization"

// roleAdmin is the minimum org role on the admin RPCs.
const roleAdmin = "admin"

// SessionOrgResolver resolves the session's active organization.
type SessionOrgResolver interface {
	SessionActiveOrg(ctx context.Context) (string, error)
}

// SessionUserResolver resolves the authenticated caller's user id.
type SessionUserResolver interface {
	SessionUserID(ctx context.Context) (string, error)
}

// RoleGuard enforces the minimum org role on the admin RPCs.
type RoleGuard interface {
	RequireRole(ctx context.Context, orgID, userID, minRole string) error
}

// ProjectAdminChecker authorizes a project-scoped admin view. It accepts
// the organization's admin/owner or an admin of the named project.
type ProjectAdminChecker interface {
	RequireProjectAdmin(ctx context.Context, projectID string) error
}

// AuditRecorder records optimization mutations best-effort.
type AuditRecorder interface {
	Record(ctx context.Context, ev *audit.AuditEvent)
}

// Service implements the optimization gRPC service (feature #50): the
// admin worklist RPCs under /api/v1/admin/optimization* and the
// org-scoped masked user RPCs under /api/v1/optimization*.
type Service struct {
	optimizationv1.UnimplementedOptimizationServiceServer

	components server.Components

	db     *gorm.DB
	repo   *Repository
	engine *Engine

	sessionOrgResolver  SessionOrgResolver
	sessionUserResolver SessionUserResolver
	roleGuard           RoleGuard
	projectAdminChecker ProjectAdminChecker
	auditRecorder       AuditRecorder
}

// New constructs the optimization service.
func New(components server.Components) *Service {
	return &Service{components: components}
}

// NewForFVT constructs an optimization service bound to a
// caller-provided GORM database for full-verification tests.
func NewForFVT(db *gorm.DB) *Service {
	return &Service{db: db, repo: NewRepository(db)}
}

// MigrateSchemaForFVT applies the optimization schema onto a
// caller-provided database.
func MigrateSchemaForFVT(db *gorm.DB) error {
	return migrateOptimizationSchema(db)
}

// migrateOptimizationSchema creates the tables and gives pre-scope rows
// their level so an upgraded installation stays readable before the next
// engine pass. It is idempotent.
func migrateOptimizationSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&Recommendation{}, &Dismissal{}, &Run{}); err != nil {
		return err
	}
	return db.Exec(
		"UPDATE optimization_recommendations SET scope = CASE "+
			"WHEN rule = ? THEN ? WHEN rule = ? THEN ? ELSE ? END WHERE scope = ''",
		RuleBatch, ScopeKey, RuleIdleService, ScopeService, ScopeOrganization,
	).Error
}

// SetSessionOrgResolver injects the session-organization resolver.
func (s *Service) SetSessionOrgResolver(r SessionOrgResolver) { s.sessionOrgResolver = r }

// SetSessionUserResolver injects the session-user resolver.
func (s *Service) SetSessionUserResolver(r SessionUserResolver) { s.sessionUserResolver = r }

// SetRoleGuard injects the org role guard.
func (s *Service) SetRoleGuard(g RoleGuard) { s.roleGuard = g }

// SetProjectAdminChecker injects the project-scoped role guard used by
// the project admin console.
func (s *Service) SetProjectAdminChecker(c ProjectAdminChecker) { s.projectAdminChecker = c }

// SetAuditRecorder injects the best-effort audit recorder.
func (s *Service) SetAuditRecorder(r AuditRecorder) { s.auditRecorder = r }

// SetCardTypeLister injects the accelerator card-type seam into the
// engine (AD14).
func (s *Service) SetCardTypeLister(l CardTypeLister) {
	if e := s.ensureEngine(); e != nil {
		e.SetCardTypeLister(l)
	}
}

// AttachToServer implements server.Service.
func (s *Service) AttachToServer(grpcServer *grpc.Server) {
	optimizationv1.RegisterOptimizationServiceServer(grpcServer, s)
}

// ServiceName implements server.Service.
func (s *Service) ServiceName() string { return ServiceName }

// GetServiceHandlerRegisterFn implements server.ServiceWithGateway.
func (s *Service) GetServiceHandlerRegisterFn() server.ServiceHandlerRegisterFn {
	return optimizationv1.RegisterOptimizationServiceHandler
}

// Migrate implements server.Migrator: it creates the three
// optimization tables.
func (s *Service) Migrate(ctx context.Context) error {
	if s.repo != nil {
		return nil
	}
	db, err := s.gormDB()
	if err != nil {
		return err
	}
	return migrateOptimizationSchema(db.WithContext(ctx))
}

// gormDB resolves the *gorm.DB from the shared components.
func (s *Service) gormDB() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	if s.components == nil || s.components.DB() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "optimization: database component unavailable")
	}
	raw := s.components.DB().GormDB()
	db, ok := raw.(*gorm.DB)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "optimization: unexpected database handle type %T", raw)
	}
	return db, nil
}

// repositories lazily wires the repository.
func (s *Service) repositories() (*Repository, error) {
	if s.repo != nil {
		return s.repo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.repo = NewRepository(db)
	return s.repo, nil
}

// ensureEngine lazily wires the engine over the shared handle.
func (s *Service) ensureEngine() *Engine {
	if s.engine != nil {
		return s.engine
	}
	db, err := s.gormDB()
	if err != nil {
		return nil
	}
	s.engine = NewEngine(db, optimizationConfig(), nil)
	return s.engine
}

// optimizationConfig returns the optimization section, falling back to
// the zero config (the engine's own guards handle unset values) when
// no configuration is loaded.
func optimizationConfig() config.OptimizationConfig {
	if cfg := config.GetConfig(); cfg != nil {
		return cfg.Optimization
	}
	return config.OptimizationConfig{}
}

// resolveSessionActor returns the caller's user id and whether a
// session is present.
func (s *Service) resolveSessionActor(ctx context.Context) (string, bool, error) {
	if s.sessionUserResolver == nil {
		return "", false, nil
	}
	userID, err := s.sessionUserResolver.SessionUserID(ctx)
	if err == nil && userID != "" {
		return userID, true, nil
	}
	if err != nil && apierrors.CodeOf(err) != apierrors.CodeSessionInvalid {
		return "", false, err
	}
	return "", false, nil
}

// actor returns the acting user id for audit, or "system" when
// unknown.
func (s *Service) actor(ctx context.Context) string {
	userID, ok, _ := s.resolveSessionActor(ctx)
	if ok {
		return userID
	}
	return "system"
}

// recordAudit records one best-effort audit event.
func (s *Service) recordAudit(ctx context.Context, action, resourceID string, metadata map[string]string) {
	if s.auditRecorder == nil {
		return
	}
	ev := &audit.AuditEvent{
		ActorUserID:  s.actor(ctx),
		ActorType:    "user",
		Action:       action,
		ResourceType: "optimization_recommendation",
		ResourceID:   resourceID,
		Result:       "success",
	}
	if metadata != nil {
		if b, err := json.Marshal(metadata); err == nil {
			ev.Metadata = string(b)
		}
	}
	s.auditRecorder.Record(ctx, ev)
}

// ---- admin surface (organization or project scoped) ----

// adminView is the server-resolved admin scope: the organization and
// optional project whose recommendations the caller may read or mutate.
type adminView struct {
	OrgID     string
	ProjectID string
	Surface   string
	Scope     QueryScope
}

// activeOrg resolves the caller's organization from the session, falling
// back to the transitional X-Organization-Id header when the session has
// none.
func (s *Service) activeOrg(ctx context.Context) (string, error) {
	if s.sessionOrgResolver != nil {
		org, err := s.sessionOrgResolver.SessionActiveOrg(ctx)
		if err != nil && apierrors.CodeOf(err) != apierrors.CodeSessionInvalid {
			return "", err
		}
		if org != "" {
			return org, nil
		}
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		for _, org := range md.Get("x-organization-id") {
			if trimmed := strings.TrimSpace(org); trimmed != "" {
				return trimmed, nil
			}
		}
	}
	return "", nil
}

// resolveAdminView resolves and authorizes an organization or project
// admin view. A platform-admin session with no organization is rejected:
// the fleet console no longer owns optimization.
func (s *Service) resolveAdminView(ctx context.Context, projectID string) (*adminView, error) {
	orgID, err := s.activeOrg(ctx)
	if err != nil {
		return nil, err
	}
	if orgID == "" {
		return nil, apierrors.New(apierrors.CodeForbidden)
	}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		if err := s.requireOrgAdmin(ctx, orgID); err != nil {
			return nil, err
		}
		return &adminView{
			OrgID:   orgID,
			Surface: SurfaceAdmin,
			Scope:   QueryScope{Kind: ScopeOrganization, OrgID: orgID},
		}, nil
	}
	if s.projectAdminChecker == nil {
		return nil, apierrors.New(apierrors.CodeUnauthorized)
	}
	if err := s.projectAdminChecker.RequireProjectAdmin(ctx, projectID); err != nil {
		return nil, err
	}
	projectOrg, err := s.projectOrganization(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if projectOrg != orgID {
		return nil, apierrors.New(apierrors.CodeProjectNotFound)
	}
	return &adminView{
		OrgID:     orgID,
		ProjectID: projectID,
		Surface:   SurfaceProject,
		Scope:     QueryScope{Kind: ScopeProject, OrgID: orgID, ProjectID: projectID},
	}, nil
}

// requireOrgAdmin enforces the admin/owner role inside one organization.
func (s *Service) requireOrgAdmin(ctx context.Context, orgID string) error {
	if s.roleGuard == nil || s.sessionUserResolver == nil {
		return apierrors.New(apierrors.CodeUnauthorized)
	}
	userID, err := s.sessionUserResolver.SessionUserID(ctx)
	if err != nil {
		return err
	}
	if userID == "" {
		return apierrors.New(apierrors.CodeUnauthorized)
	}
	return s.roleGuard.RequireRole(ctx, orgID, userID, roleAdmin)
}

// projectOrganization resolves a project's organization for the
// active-organization membership check.
func (s *Service) projectOrganization(ctx context.Context, projectID string) (string, error) {
	db, err := s.gormDB()
	if err != nil {
		return "", err
	}
	var row struct {
		OrganizationID string
	}
	err = db.WithContext(ctx).Table("projects").Select("organization_id").
		Where("id = ?", projectID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", apierrors.New(apierrors.CodeProjectNotFound)
	}
	if err != nil {
		return "", err
	}
	return row.OrganizationID, nil
}

// rowInScope reports whether a recommendation is visible at a level.
func rowInScope(row *Recommendation, scope QueryScope) bool {
	if row == nil || row.OrganizationID != scope.OrgID {
		return false
	}
	switch scope.Kind {
	case ScopeOrganization:
		return row.Scope == "" || row.Scope == ScopeOrganization ||
			row.Scope == ScopeKey || row.Scope == ScopeService
	case ScopeProject:
		return row.ProjectID == scope.ProjectID &&
			(row.Scope == ScopeProject || row.Scope == ScopeKey)
	case ScopeUser:
		return row.OwnerUserID == scope.OwnerUserID &&
			(row.Scope == ScopeUser || row.Scope == ScopeKey)
	}
	return false
}

// loadAdminScoped loads a recommendation enforcing the admin view's
// scope; a missing or out-of-scope id is 13201.
func (s *Service) loadAdminScoped(ctx context.Context, repo *Repository, id string, view *adminView) (*Recommendation, error) {
	row, err := repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !rowInScope(row, view.Scope) {
		return nil, apierrors.New(apierrors.CodeRecommendationNotFound)
	}
	return row, nil
}

// GetOptimizationOverview returns the summary cards for the resolved
// organization or project scope.
func (s *Service) GetOptimizationOverview(ctx context.Context, req *optimizationv1.GetOptimizationOverviewRequest) (*optimizationv1.GetOptimizationOverviewResponse, error) {
	view, err := s.resolveAdminView(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	overview, err := repo.OverviewScoped(ctx, view.Surface, view.Scope)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.GetOptimizationOverviewResponse{
		Response: okResponse(),
		Overview: overviewToProto(overview),
	}, nil
}

// ListOptimizationRecommendations returns the ranked, filtered worklist
// for the resolved admin scope.
func (s *Service) ListOptimizationRecommendations(ctx context.Context, req *optimizationv1.ListOptimizationRecommendationsRequest) (*optimizationv1.ListOptimizationRecommendationsResponse, error) {
	view, err := s.resolveAdminView(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if orgID := strings.TrimSpace(req.GetOrganizationId()); orgID != "" && orgID != view.OrgID {
		return nil, apierrors.New(apierrors.CodeForbidden)
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	filter, err := parseListFilters(req.GetRule(), req.GetStatus(), "", req.GetModelId(), req.GetMinSaving())
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePage(req.GetPage())
	filter.Offset, filter.Limit = offset, limit
	rows, total, err := repo.ListScoped(ctx, filter, view.Surface, view.Scope)
	if err != nil {
		return nil, err
	}
	out := make([]*optimizationv1.Recommendation, 0, len(rows))
	for i := range rows {
		out = append(out, project(&rows[i].Recommendation, rows[i].Dismissal, view.Surface))
	}
	return &optimizationv1.ListOptimizationRecommendationsResponse{
		Response:        okResponse(),
		Recommendations: out,
		PageMeta:        pageMeta(total, offset, limit),
	}, nil
}

// GetOptimizationRecommendation returns one in-scope recommendation.
func (s *Service) GetOptimizationRecommendation(ctx context.Context, req *optimizationv1.GetOptimizationRecommendationRequest) (*optimizationv1.GetOptimizationRecommendationResponse, error) {
	view, err := s.resolveAdminView(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadAdminScoped(ctx, repo, req.GetRecommendationId(), view)
	if err != nil {
		return nil, err
	}
	dismissal, err := repo.dismissalFor(ctx, view.Surface, row.Fingerprint)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.GetOptimizationRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, dismissal, view.Surface),
	}, nil
}

// DismissRecommendation records a dismissal on the resolved surface.
func (s *Service) DismissRecommendation(ctx context.Context, req *optimizationv1.DismissRecommendationRequest) (*optimizationv1.DismissRecommendationResponse, error) {
	view, err := s.resolveAdminView(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadAdminScoped(ctx, repo, req.GetRecommendationId(), view)
	if err != nil {
		return nil, err
	}
	reason, note, err := validateDismissal(req.GetReason(), req.GetNote())
	if err != nil {
		return nil, err
	}
	if err := repo.InsertDismissal(ctx, view.Surface, row.Fingerprint, reason, note, s.actor(ctx)); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, "optimization.recommendation_dismissed", row.ID, map[string]string{
		"rule":    row.Rule,
		"target":  row.TargetDisplay,
		"reason":  reason,
		"note":    note,
		"surface": view.Surface,
	})
	dismissal, err := repo.dismissalFor(ctx, view.Surface, row.Fingerprint)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.DismissRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, dismissal, view.Surface),
	}, nil
}

// RestoreRecommendation undoes a dismissal on the resolved surface.
func (s *Service) RestoreRecommendation(ctx context.Context, req *optimizationv1.RestoreRecommendationRequest) (*optimizationv1.RestoreRecommendationResponse, error) {
	view, err := s.resolveAdminView(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadAdminScoped(ctx, repo, req.GetRecommendationId(), view)
	if err != nil {
		return nil, err
	}
	if err := repo.DeleteDismissal(ctx, view.Surface, row.Fingerprint); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, "optimization.recommendation_restored", row.ID, map[string]string{
		"rule":    row.Rule,
		"target":  row.TargetDisplay,
		"surface": view.Surface,
	})
	return &optimizationv1.RestoreRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, nil, view.Surface),
	}, nil
}

// RefreshOptimization triggers an immediate engine run (FR2.4).
func (s *Service) RefreshOptimization(ctx context.Context, _ *optimizationv1.RefreshOptimizationRequest) (*optimizationv1.RefreshOptimizationResponse, error) {
	view, err := s.resolveAdminView(ctx, "")
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	engine := s.ensureEngine()
	if engine == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "optimization: engine unavailable")
	}
	started := time.Now().UTC()
	emitted, err := engine.Run(ctx, TriggerAdmin)
	if err != nil {
		engine.RunFailure(ctx, TriggerAdmin, started, err)
		return nil, err
	}
	s.recordAudit(ctx, "optimization.refreshed", "", map[string]string{
		"emitted":     strconv.Itoa(emitted),
		"duration_ms": strconv.FormatInt(time.Since(started).Milliseconds(), 10),
		"trigger":     TriggerAdmin,
	})
	overview, err := repo.OverviewScoped(ctx, view.Surface, view.Scope)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.RefreshOptimizationResponse{
		Response: okResponse(),
		Overview: overviewToProto(overview),
	}, nil
}

// ---- user surface (caller's own API keys; masked: R1/R2/R4 only) ----

// resolveOrg resolves the caller's active organization (the user
// surface's scope).
func (s *Service) resolveOrg(ctx context.Context) (string, error) {
	if s.sessionOrgResolver == nil {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	orgID, err := s.sessionOrgResolver.SessionActiveOrg(ctx)
	if err != nil {
		return "", err
	}
	if orgID == "" {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	return orgID, nil
}

// resolveUserScope returns the caller's own scope: their organization
// plus their user id, which is the ownership boundary for the end-user
// worklist.
func (s *Service) resolveUserScope(ctx context.Context) (QueryScope, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return QueryScope{}, err
	}
	if s.sessionUserResolver == nil {
		return QueryScope{}, apierrors.New(apierrors.CodeUnauthorized)
	}
	userID, err := s.sessionUserResolver.SessionUserID(ctx)
	if err != nil {
		return QueryScope{}, err
	}
	if userID == "" {
		return QueryScope{}, apierrors.New(apierrors.CodeUnauthorized)
	}
	return QueryScope{Kind: ScopeUser, OrgID: orgID, OwnerUserID: userID}, nil
}

// GetMyOptimization returns the caller org's summary and first page
// (FR4.1).
func (s *Service) GetMyOptimization(ctx context.Context, _ *optimizationv1.GetMyOptimizationRequest) (*optimizationv1.GetMyOptimizationResponse, error) {
	scope, err := s.resolveUserScope(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	overview, err := repo.OverviewScoped(ctx, SurfaceUser, scope)
	if err != nil {
		return nil, err
	}
	rows, _, err := repo.ListScoped(ctx, Filter{Limit: 20}, SurfaceUser, scope)
	if err != nil {
		return nil, err
	}
	out := make([]*optimizationv1.Recommendation, 0, len(rows))
	for i := range rows {
		out = append(out, project(&rows[i].Recommendation, rows[i].Dismissal, SurfaceUser))
	}
	return &optimizationv1.GetMyOptimizationResponse{
		Response:        okResponse(),
		Overview:        overviewToProto(overview),
		Recommendations: out,
	}, nil
}

// ListMyOptimizationRecommendations returns the caller org's filtered
// worklist (FR4.2).
func (s *Service) ListMyOptimizationRecommendations(ctx context.Context, req *optimizationv1.ListMyOptimizationRecommendationsRequest) (*optimizationv1.ListMyOptimizationRecommendationsResponse, error) {
	scope, err := s.resolveUserScope(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	filter, err := parseListFilters(req.GetRule(), req.GetStatus(), "", "", req.GetMinSaving())
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePage(req.GetPage())
	filter.Offset, filter.Limit = offset, limit
	rows, total, err := repo.ListScoped(ctx, filter, SurfaceUser, scope)
	if err != nil {
		return nil, err
	}
	out := make([]*optimizationv1.Recommendation, 0, len(rows))
	for i := range rows {
		out = append(out, project(&rows[i].Recommendation, rows[i].Dismissal, SurfaceUser))
	}
	return &optimizationv1.ListMyOptimizationRecommendationsResponse{
		Response:        okResponse(),
		Recommendations: out,
		PageMeta:        pageMeta(total, offset, limit),
	}, nil
}

// GetMyOptimizationRecommendation returns one of the caller org's
// recommendations; a foreign org's or an R3 row is 13201 (AC9).
func (s *Service) GetMyOptimizationRecommendation(ctx context.Context, req *optimizationv1.GetMyOptimizationRecommendationRequest) (*optimizationv1.GetMyOptimizationRecommendationResponse, error) {
	scope, err := s.resolveUserScope(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadScoped(ctx, repo, req.GetRecommendationId(), scope)
	if err != nil {
		return nil, err
	}
	dismissal, err := repo.dismissalFor(ctx, SurfaceUser, row.Fingerprint)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.GetMyOptimizationRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, dismissal, SurfaceUser),
	}, nil
}

// DismissMyRecommendation records the tenant's own dismissal (FR3.4).
func (s *Service) DismissMyRecommendation(ctx context.Context, req *optimizationv1.DismissMyRecommendationRequest) (*optimizationv1.DismissMyRecommendationResponse, error) {
	scope, err := s.resolveUserScope(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadScoped(ctx, repo, req.GetRecommendationId(), scope)
	if err != nil {
		return nil, err
	}
	reason, note, err := validateDismissal(req.GetReason(), req.GetNote())
	if err != nil {
		return nil, err
	}
	if err := repo.InsertDismissal(ctx, SurfaceUser, row.Fingerprint, reason, note, s.actor(ctx)); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, "optimization.recommendation_dismissed", row.ID, map[string]string{
		"rule":    row.Rule,
		"target":  row.TargetDisplay,
		"reason":  reason,
		"note":    note,
		"surface": SurfaceUser,
	})
	dismissal, err := repo.dismissalFor(ctx, SurfaceUser, row.Fingerprint)
	if err != nil {
		return nil, err
	}
	return &optimizationv1.DismissMyRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, dismissal, SurfaceUser),
	}, nil
}

// RestoreMyRecommendation undoes the tenant's own dismissal (FR3.4).
func (s *Service) RestoreMyRecommendation(ctx context.Context, req *optimizationv1.RestoreMyRecommendationRequest) (*optimizationv1.RestoreMyRecommendationResponse, error) {
	scope, err := s.resolveUserScope(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositories()
	if err != nil {
		return nil, err
	}
	row, err := s.loadScoped(ctx, repo, req.GetRecommendationId(), scope)
	if err != nil {
		return nil, err
	}
	if err := repo.DeleteDismissal(ctx, SurfaceUser, row.Fingerprint); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, "optimization.recommendation_restored", row.ID, map[string]string{
		"rule":    row.Rule,
		"target":  row.TargetDisplay,
		"surface": SurfaceUser,
	})
	return &optimizationv1.RestoreMyRecommendationResponse{
		Response:       okResponse(),
		Recommendation: project(row, nil, SurfaceUser),
	}, nil
}

// loadScoped loads a recommendation enforcing the caller's own scope;
// another user's, another organization's or an R3 row is 13201 (AC9).
func (s *Service) loadScoped(ctx context.Context, repo *Repository, id string, scope QueryScope) (*Recommendation, error) {
	row, err := repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !rowInScope(row, scope) {
		return nil, apierrors.New(apierrors.CodeRecommendationNotFound)
	}
	return row, nil
}

// ---- helpers ----

// parseListFilters validates and normalizes the shared list filters
// (§5.4; invalid values are 13205).
func parseListFilters(rule, status, orgID, modelID, minSaving string) (Filter, error) {
	filter := Filter{
		Rule:    strings.TrimSpace(rule),
		Status:  strings.TrimSpace(status),
		OrgID:   strings.TrimSpace(orgID),
		ModelID: strings.TrimSpace(modelID),
	}
	if filter.Rule != "" {
		valid := false
		for _, r := range Rules {
			if filter.Rule == r {
				valid = true
				break
			}
		}
		if !valid {
			return filter, apierrors.New(apierrors.CodeOptimizationRangeInvalid)
		}
	}
	switch filter.Status {
	case "", StatusActive, StatusDismissed, StatusAll:
	default:
		return filter, apierrors.New(apierrors.CodeOptimizationRangeInvalid)
	}
	if minSaving != "" {
		v, err := strconv.ParseFloat(strings.TrimSpace(minSaving), 64)
		if err != nil || v < 0 {
			return filter, apierrors.New(apierrors.CodeOptimizationRangeInvalid)
		}
		filter.MinSaving = v
	}
	return filter, nil
}

// validateDismissal checks the reason/note shape (§5.4; 13203).
func validateDismissal(reason, note string) (string, string, error) {
	reason = strings.TrimSpace(reason)
	note = strings.TrimSpace(note)
	valid := false
	for _, r := range DismissReasons {
		if reason == r {
			valid = true
			break
		}
	}
	if !valid {
		return "", "", apierrors.New(apierrors.CodeRecommendationDismissReasonInvalid)
	}
	if len(note) > maxDismissNoteLen {
		return "", "", apierrors.New(apierrors.CodeRecommendationDismissReasonInvalid)
	}
	if reason == ReasonOther && note == "" {
		return "", "", apierrors.New(apierrors.CodeRecommendationDismissReasonInvalid)
	}
	return reason, note, nil
}

// normalizePage clamps the page request.
func normalizePage(page *commonv1.PageRequest) (offset, limit int) {
	offset = int(page.GetOffset())
	limit = int(page.GetLimit())
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return offset, limit
}

// pageMeta builds the standard page meta.
func pageMeta(total int64, offset, limit int) *commonv1.PageMeta {
	return &commonv1.PageMeta{
		Total:  total,
		Offset: int64(offset),
		Limit:  int32(limit), //nolint:gosec // limit is capped at 100 by normalizePage.
	}
}

// okResponse is the standard success envelope.
func okResponse() *commonv1.Response {
	return &commonv1.Response{Code: 0, Message: "OK"}
}

// project maps a row + derived dismissal to the proto projection for
// one surface (AD11/AD16): status and dismissed_* from the dismissal,
// acting_page from the surface's jsonb column, the saving formatted to
// 2 decimals as a string.
func project(row *Recommendation, dismissal *Dismissal, surface string) *optimizationv1.Recommendation {
	out := &optimizationv1.Recommendation{
		RecommendationId:       row.ID,
		Rule:                   row.Rule,
		TargetType:             row.TargetType,
		TargetId:               row.TargetID,
		TargetDisplay:          row.TargetDisplay,
		Suggestion:             row.Suggestion,
		EstimatedMonthlySaving: formatSaving(row.EstimatedMonthlySaving),
		Currency:               row.Currency,
		InputsJson:             string(row.Inputs),
		Arithmetic:             row.Arithmetic,
		Status:                 StatusActive,
		Fingerprint:            row.Fingerprint,
		FirstSeenAt:            row.FirstSeenAt.Unix(),
		LastComputedAt:         row.LastComputedAt.Unix(),
		SavingsBasis:           row.SavingsBasis,
		Beneficiary:            row.Beneficiary,
	}
	if len(row.Assumptions) > 0 && string(row.Assumptions) != "[]" {
		if err := json.Unmarshal(row.Assumptions, &out.Assumptions); err != nil {
			out.Assumptions = nil
		}
	}
	if dismissal != nil {
		out.Status = StatusDismissed
		out.DismissedReason = dismissal.Reason
		out.DismissedNote = dismissal.Note
		out.DismissedBy = dismissal.DismissedBy
		out.DismissedAt = dismissal.DismissedAt.Unix()
	}
	// The acting link is the surface's variant (AD16).
	linkJSON := row.ActingPageAdmin
	if surface == SurfaceUser {
		linkJSON = row.ActingPageUser
	}
	var link ActingLink
	if len(linkJSON) > 0 {
		_ = json.Unmarshal(linkJSON, &link)
	}
	out.ActingPage = &optimizationv1.ActingPage{Route: link.Route, Label: link.Label}
	// R1's alternatives.
	if len(row.Alternatives) > 0 && string(row.Alternatives) != "[]" {
		var entries []AlternativeEntry
		if err := json.Unmarshal(row.Alternatives, &entries); err == nil {
			for _, e := range entries {
				out.Alternatives = append(out.Alternatives, &optimizationv1.AlternativeModel{
					ModelId:                e.ModelID,
					ModelName:              e.ModelName,
					EstimatedMonthlySaving: formatSaving(e.EstimatedMonthlySaving),
					InputPricePerMillion:   formatPrice2(e.InputPricePerMillion),
					OutputPricePerMillion:  formatPrice2(e.OutputPricePerMillion),
				})
			}
		}
	}
	return out
}

// overviewToProto maps the aggregate row to the proto overview.
func overviewToProto(row *OverviewRow) *optimizationv1.OptimizationOverview {
	out := &optimizationv1.OptimizationOverview{
		TotalEstimatedMonthlySaving:    formatSaving(row.TotalSaving),
		ActiveCount:                    row.ActiveCount,
		DismissedCount:                 row.DismissedCount,
		CustomerEstimatedMonthlySaving: formatSaving(row.CustomerSaving),
		PlatformEstimatedMonthlySaving: formatSaving(row.PlatformSaving),
	}
	for _, rule := range Rules {
		if count, ok := row.CountByRule[rule]; ok {
			out.CountByRule = append(out.CountByRule, &optimizationv1.RuleCount{Rule: rule, Count: count})
		}
	}
	if !row.LastRefreshAt.IsZero() {
		out.LastRefreshAt = row.LastRefreshAt.Unix()
	}
	if row.TopOrgID != "" {
		out.TopOrganizationId = row.TopOrgID
		out.TopOrganizationName = row.TopOrgName
		out.TopOrganizationSaving = formatSaving(row.TopOrgSaving)
	}
	return out
}

// formatSaving renders a money value with exactly 2 decimals.
func formatSaving(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// formatPrice2 renders a per-million rate with 2 decimals.
func formatPrice2(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}
