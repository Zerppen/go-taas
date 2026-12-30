package billing

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// AC3: the CSV has a UTF-8 BOM, quoted fields, a header row, and one row
// per (bucket × dimension-value).
func TestRenderCSV(t *testing.T) {
	report := &Report{
		Dimension:   ReportDimensionModel,
		Granularity: ReportGranularityDaily,
		Timezone:    "UTC",
	}
	rows := []ReportBucketRow{
		{Bucket: 1000, ModelID: "model-a", RequestCount: 2, PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, CostCents: 125, Currency: "USD"},
		{Bucket: 1000, ModelID: "model-b", RequestCount: 1, PromptTokens: 5, CompletionTokens: 5, TotalTokens: 10, CostCents: 50, Currency: "USD"},
	}
	csv, err := renderCSV(report, rows)
	require.NoError(t, err)

	// UTF-8 BOM.
	assert.True(t, strings.HasPrefix(csv, "\xEF\xBB\xBF"))
	// Header row.
	lines := strings.Split(strings.TrimSuffix(csv, "\n"), "\n")
	assert.Equal(t, 3, len(lines))
	assert.Contains(t, lines[0], "bucket")
	assert.Contains(t, lines[0], "cost")
	assert.Contains(t, lines[0], "currency")
	// One row per model.
	assert.Contains(t, lines[1], "model-a")
	assert.Contains(t, lines[2], "model-b")
	// Cost rendered as decimal.
	assert.Contains(t, lines[1], "1.25")
}

// FR2.4/AD3/AD5: the bucket is rendered in the report timezone, only the
// selected dimension's id/name columns are populated, and names flow
// through from the aggregation row.
func TestRenderCSVAppliesTimezoneAndDimensionColumns(t *testing.T) {
	report := &Report{
		Dimension:   ReportDimensionModel,
		Granularity: ReportGranularityHourly,
		Timezone:    "Asia/Shanghai",
	}
	rows := []ReportBucketRow{{
		Bucket:         time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC).Unix(),
		OrganizationID: "org-a", OrganizationName: "Org A",
		APIKeyID: "key-1", APIKeyName: "Key One",
		ModelID: "model-a", ModelName: "Model A",
		RequestCount: 1, Currency: "USD",
	}}
	csvText, err := renderCSV(report, rows)
	require.NoError(t, err)

	// Strip the BOM before parsing and assert by column name.
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(csvText, "\xEF\xBB\xBF")))
	records, err := reader.ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	col := make(map[string]int, len(records[0]))
	for i, name := range records[0] {
		col[name] = i
	}
	row := records[1]
	assert.Equal(t, "2026-12-04 15:00", row[col["bucket"]])
	assert.Equal(t, "Asia/Shanghai", row[col["timezone"]])
	assert.Equal(t, "model-a", row[col["model_id"]])
	assert.Equal(t, "Model A", row[col["model_name"]])
	assert.Empty(t, row[col["organization_id"]])
	assert.Empty(t, row[col["organization_name"]])
	assert.Empty(t, row[col["api_key_id"]])
	assert.Empty(t, row[col["api_key_name"]])
}

// Section 10: the CSV-injection guard prefixes formula-leading cells.
func TestCSVInjectionGuard(t *testing.T) {
	assert.Equal(t, "'=SUM(A1)", csvInjectionGuard("=SUM(A1)"))
	assert.Equal(t, "'+cmd", csvInjectionGuard("+cmd"))
	assert.Equal(t, "'-1", csvInjectionGuard("-1"))
	assert.Equal(t, "'@x", csvInjectionGuard("@x"))
	assert.Equal(t, "plain", csvInjectionGuard("plain"))
	assert.Equal(t, "", csvInjectionGuard(""))
}

// csvField quoting.
func TestCSVFieldQuoting(t *testing.T) {
	assert.Equal(t, `"a,b"`, csvField("a,b"))
	assert.Equal(t, `"a""b"`, csvField(`a"b`))
	assert.Equal(t, "plain", csvField("plain"))
}
