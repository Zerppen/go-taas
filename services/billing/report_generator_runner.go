package billing

import (
	"context"
	"time"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
)

// ReportGeneratorRunner periodically picks up pending reports, aggregates
// charge_records, renders the CSV and marks each report ready or failed
// (feature-25 AD1). It is a server.Runner; generation is a pure DB
// aggregation within the billing module, so an in-process runner is
// appropriate (no K8s resource involved).
type ReportGeneratorRunner struct {
	service  *Service
	interval time.Duration
}

// NewReportGeneratorRunner constructs the runner.
func NewReportGeneratorRunner(service *Service, interval time.Duration) *ReportGeneratorRunner {
	return &ReportGeneratorRunner{service: service, interval: interval}
}

// Run implements server.Runner: it ticks until the context is cancelled.
func (r *ReportGeneratorRunner) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := r.RunOnce(ctx); err != nil {
				logger.S().Warnw("billing: report generation pass failed", "err", err)
			}
		}
	}
}

// RunOnce performs one report-generation pass: for each pending report,
// aggregate charge_records, render the CSV and mark the report ready or
// failed. Extracted for tests.
func (r *ReportGeneratorRunner) RunOnce(ctx context.Context) error {
	repo, err := r.service.reportRepository()
	if err != nil {
		return err
	}
	for {
		report, err := repo.NextPendingReport(ctx)
		if err != nil {
			return err
		}
		if report == nil {
			return nil
		}
		if err := r.service.generateReport(ctx, report); err != nil {
			logger.S().Warnw("billing: report generation failed", "report_id", report.ID, "err", err)
		}
	}
}

// generateReport aggregates charge_records for one pending report,
// renders the CSV and marks the report ready or failed.
func (s *Service) generateReport(ctx context.Context, report *Report) error {
	repo, err := s.reportRepository()
	if err != nil {
		return err
	}
	bucketSize := int64(86400)
	if report.Granularity == ReportGranularityHourly {
		bucketSize = 3600
	}
	location, err := time.LoadLocation(report.Timezone)
	if err != nil || report.Timezone == "" {
		location = time.UTC
	}
	rows, err := repo.AggregateChargeRecords(ctx, report.OrganizationID, report.Since, report.Until, bucketSize, report.Dimension, location)
	if err != nil {
		_ = repo.UpdateReportStatus(ctx, report.ID, ReportStatusFailed, 0, 0, "", "aggregation failed")
		return err
	}
	if err := s.resolveReportNames(ctx, report.Dimension, rows); err != nil {
		_ = repo.UpdateReportStatus(ctx, report.ID, ReportStatusFailed, 0, 0, "", "name lookup failed")
		return err
	}
	watermark, err := repo.ChargeWatermark(ctx, report.OrganizationID, report.Since, report.Until, bucketSize, location)
	if err != nil {
		_ = repo.UpdateReportStatus(ctx, report.ID, ReportStatusFailed, 0, 0, "", "watermark failed")
		return err
	}
	csv, err := renderCSV(report, rows)
	if err != nil {
		_ = repo.UpdateReportStatus(ctx, report.ID, ReportStatusFailed, 0, 0, "", "csv render failed")
		return err
	}
	return repo.UpdateReportStatus(ctx, report.ID, ReportStatusReady, int64(len(rows)), watermark, csv, "")
}

// reportNameColumn returns the catalog table and display-name column for
// a report dimension. An unknown dimension has no names to resolve.
func reportNameColumn(dimension string) (table, column string) {
	switch dimension {
	case ReportDimensionOrganization:
		return "organizations", "display_name"
	case ReportDimensionAPIKey:
		return "api_keys", "name"
	case ReportDimensionModel:
		return "models", "name"
	}
	return "", ""
}

// resolveReportNames fills the display-name field for the selected
// dimension. The CSV only carries the dimension column and its name, so
// one batched lookup per report is enough and does not suffer N+1
// queries for a report with many buckets.
func (s *Service) resolveReportNames(ctx context.Context, dimension string, rows []ReportBucketRow) error {
	table, column := reportNameColumn(dimension)
	if table == "" || len(rows) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(rows))
	ids := make([]string, 0, len(rows))
	for i := range rows {
		var id string
		switch dimension {
		case ReportDimensionOrganization:
			id = rows[i].OrganizationID
		case ReportDimensionAPIKey:
			id = rows[i].APIKeyID
		case ReportDimensionModel:
			id = rows[i].ModelID
		}
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	db, err := s.gormDB()
	if err != nil {
		return err
	}
	type nameRow struct {
		ID   string
		Name string
	}
	var found []nameRow
	if err := db.WithContext(ctx).Table(table).
		Select("id, "+column+" AS name").
		Where("id IN ?", ids).
		Scan(&found).Error; err != nil {
		return apierrors.Wrap(apierrors.CodeInternal, err, "billing: report name lookup failed")
	}
	names := make(map[string]string, len(found))
	for _, row := range found {
		names[row.ID] = row.Name
	}
	for i := range rows {
		switch dimension {
		case ReportDimensionOrganization:
			rows[i].OrganizationName = names[rows[i].OrganizationID]
		case ReportDimensionAPIKey:
			rows[i].APIKeyName = names[rows[i].APIKeyID]
		case ReportDimensionModel:
			rows[i].ModelName = names[rows[i].ModelID]
		}
	}
	return nil
}
