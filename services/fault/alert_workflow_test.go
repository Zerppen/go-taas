package fault

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-taas/go-taas/pkg/mq"
	faultv1 "github.com/go-taas/go-taas/proto/taas/fault/v1"
)

func TestAcknowledgeAndAssignIncident(t *testing.T) {
	svc := newTestEnv(t, true)
	ctx := context.Background()
	id := seedIncident(t, svc, CauseServiceCrashLoop, TargetService, "svc-a")

	resp, err := svc.AcknowledgeIncident(ctx, &faultv1.AcknowledgeIncidentRequest{IncidentId: id})
	require.NoError(t, err)
	assert.Equal(t, "u-admin", resp.GetIncident().GetAcknowledgedBy())
	assert.NotZero(t, resp.GetIncident().GetAcknowledgedAt())

	// Acknowledging again is idempotent and keeps the original actor.
	resp2, err := svc.AcknowledgeIncident(ctx, &faultv1.AcknowledgeIncidentRequest{IncidentId: id})
	require.NoError(t, err)
	assert.Equal(t, resp.GetIncident().GetAcknowledgedAt(), resp2.GetIncident().GetAcknowledgedAt())

	assigned, err := svc.AssignIncident(ctx, &faultv1.AssignIncidentRequest{IncidentId: id, Owner: "u-oncall"})
	require.NoError(t, err)
	assert.Equal(t, "u-oncall", assigned.GetIncident().GetOwner())

	cleared, err := svc.AssignIncident(ctx, &faultv1.AssignIncidentRequest{IncidentId: id, Owner: ""})
	require.NoError(t, err)
	assert.Empty(t, cleared.GetIncident().GetOwner())
}

func TestSilenceIncidentAndClear(t *testing.T) {
	svc := newTestEnv(t, true)
	ctx := context.Background()
	id := seedIncident(t, svc, CauseServiceCrashLoop, TargetService, "svc-silence")
	until := time.Now().Add(time.Hour).Unix()

	resp, err := svc.SilenceIncident(ctx, &faultv1.SilenceIncidentRequest{IncidentId: id, Until: until, Reason: "planned maintenance"})
	require.NoError(t, err)
	assert.Equal(t, until, resp.GetIncident().GetSilencedUntil())
	assert.Equal(t, "planned maintenance", resp.GetIncident().GetSilenceReason())
	assert.Equal(t, "u-admin", resp.GetIncident().GetSilencedBy())

	cleared, err := svc.SilenceIncident(ctx, &faultv1.SilenceIncidentRequest{IncidentId: id})
	require.NoError(t, err)
	assert.Zero(t, cleared.GetIncident().GetSilencedUntil())
	assert.Empty(t, cleared.GetIncident().GetSilenceReason())

	// A silence in the past is rejected.
	_, err = svc.SilenceIncident(ctx, &faultv1.SilenceIncidentRequest{IncidentId: id, Until: time.Now().Add(-time.Minute).Unix()})
	assert.Error(t, err)
}

func TestEscalateAndFalsePositive(t *testing.T) {
	svc := newTestEnv(t, true)
	ctx := context.Background()
	id := seedIncident(t, svc, CauseServiceCrashLoop, TargetService, "svc-escalate")
	esc, err := svc.EscalateIncident(ctx, &faultv1.EscalateIncidentRequest{IncidentId: id, Reason: "no response", Owner: "u-lead"})
	require.NoError(t, err)
	assert.Equal(t, int32(1), esc.GetIncident().GetEscalationLevel())
	assert.Equal(t, "u-lead", esc.GetIncident().GetOwner())
	assert.Equal(t, "u-admin", esc.GetIncident().GetEscalatedBy())

	fp, err := svc.MarkIncidentFalsePositive(ctx, &faultv1.MarkIncidentFalsePositiveRequest{IncidentId: id, Reason: "maintenance window"})
	require.NoError(t, err)
	assert.True(t, fp.GetIncident().GetFalsePositive())
	assert.Equal(t, "u-admin", fp.GetIncident().GetFalsePositiveBy())

	// A false positive is terminal: further triage is rejected.
	_, err = svc.AcknowledgeIncident(ctx, &faultv1.AcknowledgeIncidentRequest{IncidentId: id})
	assert.Error(t, err)
}

func TestSignalConsumerDeduplicatesActiveIncident(t *testing.T) {
	db := newTestDB(t)
	repo := NewRepository(db)
	client := mq.NewFake()
	consumer := NewSignalConsumer(client, repo, NewClassifier(), nil, 1, 3, time.Minute)
	ctx := context.Background()
	body, _ := json.Marshal(faultSignal{TargetType: TargetService, TargetName: "svc-dup", SignalType: "oom_killed", Detail: "oom"})
	require.NoError(t, consumer.handle(ctx, mq.Message{Body: body}))
	require.NoError(t, consumer.handle(ctx, mq.Message{Body: body}))
	rows, _, err := repo.ListIncidents(ctx, IncidentListFilter{Limit: 20})
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}
