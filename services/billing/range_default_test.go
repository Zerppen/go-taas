package billing

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBillingRangeDefaultsToCurrentMonth(t *testing.T) {
	before := time.Now().UTC()
	since, until, err := validateBillingRange(0, 0)
	require.NoError(t, err)
	after := time.Now().UTC()

	monthStart := time.Date(before.Year(), before.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
	assert.Equal(t, monthStart, since, "default since is the current UTC month start, not 24h")
	assert.GreaterOrEqual(t, until, before.Unix())
	assert.LessOrEqual(t, until, after.Unix()+1)
}
