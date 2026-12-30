package billing

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

// FR1.4: an admin report without organization_id spans every tenant,
// even when the administrator's session has an active organization.
func TestAdminReportWithoutOrganizationIsFleetWide(t *testing.T) {
	svc := newBillingTestService(t)
	svc.SetSessionOrgResolver(fakeSessionOrgResolver{org: "org-a"})

	fleet, err := svc.CreateReport(adminCtx(), &billingv1.CreateReportRequest{
		Name: "fleet", Dimension: billingv1.ReportDimension_REPORT_DIMENSION_MODEL,
		Granularity: billingv1.ReportGranularity_REPORT_GRANULARITY_DAILY,
	})
	require.NoError(t, err)
	repo, err := svc.reportRepository()
	require.NoError(t, err)
	stored, err := repo.FindReportByID(t.Context(), fleet.GetReport().GetReportId())
	require.NoError(t, err)
	assert.Empty(t, stored.OrganizationID)

	scoped, err := svc.CreateReport(adminCtx(), &billingv1.CreateReportRequest{
		Name: "tenant", OrganizationId: "org-b",
		Dimension:   billingv1.ReportDimension_REPORT_DIMENSION_MODEL,
		Granularity: billingv1.ReportGranularity_REPORT_GRANULARITY_DAILY,
	})
	require.NoError(t, err)
	stored, err = repo.FindReportByID(t.Context(), scoped.GetReport().GetReportId())
	require.NoError(t, err)
	assert.Equal(t, "org-b", stored.OrganizationID)

	list, err := svc.ListReports(adminCtx(), &billingv1.ListReportsRequest{})
	require.NoError(t, err)
	require.Len(t, list.GetReports(), 2, "the unfiltered admin list is not narrowed to the active org")
}
