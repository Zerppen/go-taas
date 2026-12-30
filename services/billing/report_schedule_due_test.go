package billing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNextScheduleRunUsesLocalMidnight(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	// 2026-12-30 23:00 in Shanghai; the next daily boundary is local midnight.
	last := time.Date(2026, 12, 30, 23, 0, 0, 0, shanghai)
	assert.Equal(t, time.Date(2026, 12, 31, 0, 0, 0, 0, shanghai),
		nextScheduleRun(last, ReportFrequencyDaily, shanghai))

	// Weekly waits for the next Monday, not seven days from any weekday.
	wednesday := time.Date(2026, 12, 30, 12, 0, 0, 0, shanghai)
	assert.Equal(t, time.Date(2027, 1, 4, 0, 0, 0, 0, shanghai),
		nextScheduleRun(wednesday, ReportFrequencyWeekly, shanghai))
	// A run exactly on Monday midnight advances a full week.
	monday := time.Date(2027, 1, 4, 0, 0, 0, 0, shanghai)
	assert.Equal(t, time.Date(2027, 1, 11, 0, 0, 0, 0, shanghai),
		nextScheduleRun(monday, ReportFrequencyWeekly, shanghai))

	// Monthly advances to the first day of the next local month.
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, shanghai),
		nextScheduleRun(wednesday, ReportFrequencyMonthly, shanghai))
}

func TestScheduleDueUsesTimezoneAndCadence(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	last := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC) // 23:00 Shanghai
	sched := &ReportSchedule{
		Frequency: ReportFrequencyDaily, Timezone: "Asia/Shanghai", LastRunAt: &last,
	}
	// Next daily boundary is 2026-12-31 00:00 Shanghai = 16:00 UTC.
	assert.False(t, scheduleDue(sched, time.Date(2026, 12, 30, 15, 59, 0, 0, time.UTC)))
	assert.True(t, scheduleDue(sched, time.Date(2026, 12, 30, 16, 1, 0, 0, time.UTC)))
	assert.Equal(t, time.Date(2026, 12, 31, 0, 0, 0, 0, shanghai),
		nextScheduleRun(last, ReportFrequencyDaily, shanghai))

	// No last run: due immediately regardless of cadence.
	assert.True(t, scheduleDue(&ReportSchedule{Frequency: ReportFrequencyMonthly, Timezone: "UTC"},
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
}

func TestMaterializeLastMonthUsesScheduleTimezone(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-01-01 00:30 Shanghai is still 2025-12-31 in UTC. The previous
	// calendar month in Shanghai is December 2025, not November.
	now := time.Date(2026, 1, 1, 0, 30, 0, 0, shanghai)
	since, until := materializeRelativeRange(RelativeRangeLastMonth, now, shanghai)
	assert.Equal(t, time.Date(2025, 12, 1, 0, 0, 0, 0, shanghai).Unix(), since)
	assert.Equal(t, time.Date(2025, 12, 31, 23, 59, 59, 0, shanghai).Unix(), until)
}
