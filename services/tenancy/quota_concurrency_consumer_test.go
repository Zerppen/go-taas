package tenancy

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/server"
)

// fakeConsumerMQComponents exposes a fake broker through the server seam.
type fakeConsumerMQComponents struct {
	client mq.Client
}

func (f *fakeConsumerMQComponents) DB() server.DBComponent       { return nil }
func (f *fakeConsumerMQComponents) Redis() server.RedisComponent { return nil }
func (f *fakeConsumerMQComponents) MQ() server.MQComponent {
	if f.client == nil {
		return nil
	}
	return fakeConsumerMQComponent{client: f.client}
}

type fakeConsumerMQComponent struct{ client mq.Client }

func (f fakeConsumerMQComponent) Publish(ctx context.Context, subject string, body []byte, headers map[string]string) error {
	return f.client.Publish(ctx, subject, body, headers)
}
func (f fakeConsumerMQComponent) Client() any { return f.client }

func TestConcurrencyConsumerUsesInMemorySnapshots(t *testing.T) {
	client := mq.NewFake()
	consumer := NewConcurrencyConsumer(client, 0)
	require.Equal(t, 2*time.Minute, consumer.staleAfter, "zero falls back to the default window")
	assert.Zero(t, consumer.CurrentInFlight("org-a"))

	subject := mq.DefaultSubjects().QuotaOrgsConcurrency
	require.NoError(t, consumer.Run(context.Background()))
	require.NoError(t, client.Publish(context.Background(), subject,
		[]byte(`{"organization_id":"org-a","in_flight":3}`), nil))
	assert.EqualValues(t, 3, consumer.CurrentInFlight("org-a"))

	// Malformed and unkeyed reports are ignored.
	consumer.HandleForTest(mq.Message{Subject: subject, Body: []byte(`not json`)})
	consumer.HandleForTest(mq.Message{Subject: subject, Body: []byte(`{"in_flight":9}`)})
	assert.EqualValues(t, 3, consumer.CurrentInFlight("org-a"))

	consumer.mu.Lock()
	snap := consumer.snapshots["org-a"]
	snap.reportedAt = time.Now().Add(-time.Hour)
	consumer.snapshots["org-a"] = snap
	consumer.mu.Unlock()
	assert.Zero(t, consumer.CurrentInFlight("org-a"), "a stale snapshot reads as zero")

	var nilConsumer *ConcurrencyConsumer
	assert.Zero(t, nilConsumer.CurrentInFlight("org-a"))
}

func TestConcurrencyConsumerRunnerRequiresMQ(t *testing.T) {
	assert.Nil(t, NewConcurrencyConsumerRunner(nil))
	assert.Nil(t, NewConcurrencyConsumerRunner(&fakeConsumerMQComponents{}))
	runner := NewConcurrencyConsumerRunner(&fakeConsumerMQComponents{client: mq.NewFake()})
	require.NotNil(t, runner)
	assert.Equal(t, 2*time.Minute, runner.staleAfter)
}
