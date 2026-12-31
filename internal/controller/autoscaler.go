package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
)

const autoscalingStatusInterval = 15 * time.Second

type concurrencyReport struct {
	ServiceID string `json:"service_id"`
	InFlight  int    `json:"in_flight"`
}

// runtimeAutoscaler is a deliberately small controller-side autoscaler. It
// consumes the gateway's existing concurrency reports, evaluates the policy
// already carried by changeEvent, and republishes a normal desired-state event.
// Workload creation, readiness, ownership and teardown remain in the existing
// reconciler path; this avoids maintaining a second Kubernetes implementation.
type runtimeAutoscaler struct {
	reconciler *k8sReconciler
	mu         sync.RWMutex
	events     map[string]changeEvent
	inFlight   map[string]int
	lastScale  map[string]time.Time
}

func newRuntimeAutoscaler(r *k8sReconciler) *runtimeAutoscaler {
	return &runtimeAutoscaler{
		reconciler: r,
		events:     make(map[string]changeEvent),
		inFlight:   make(map[string]int),
		lastScale:  make(map[string]time.Time),
	}
}

// remember adds a successfully reconciled autoscaled service to the in-memory
// working set. Services without an enabled policy are deliberately excluded.
func (a *runtimeAutoscaler) remember(evt changeEvent) {
	if a == nil || evt.ServiceID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		delete(a.events, evt.ServiceID)
		delete(a.inFlight, evt.ServiceID)
		delete(a.lastScale, evt.ServiceID)
		return
	}
	a.events[evt.ServiceID] = evt
}

func (a *runtimeAutoscaler) forget(serviceID string) {
	if a == nil || serviceID == "" {
		return
	}
	a.mu.Lock()
	delete(a.events, serviceID)
	delete(a.inFlight, serviceID)
	delete(a.lastScale, serviceID)
	a.mu.Unlock()
}

// ApplyConcurrencyReport is called by the durable concurrency subscription.
func (r *k8sReconciler) ApplyConcurrencyReport(ctx context.Context, msg mq.Message) error {
	if r.autoscaler == nil {
		return nil
	}
	return r.autoscaler.applyConcurrency(ctx, msg)
}

func (a *runtimeAutoscaler) applyConcurrency(ctx context.Context, msg mq.Message) error {
	var report concurrencyReport
	if err := json.Unmarshal(msg.Body, &report); err != nil {
		logger.S().Warnw("controller: malformed inference concurrency report; skipping", "subject", msg.Subject, "err", err)
		return nil
	}
	if report.ServiceID == "" {
		logger.S().Warnw("controller: concurrency report missing service_id; skipping", "subject", msg.Subject)
		return nil
	}
	if report.InFlight < 0 {
		report.InFlight = 0
	}

	a.mu.Lock()
	a.inFlight[report.ServiceID] = report.InFlight
	evt, ok := a.events[report.ServiceID]
	if !ok || evt.Autoscaling == nil || !evt.Autoscaling.Enabled {
		a.mu.Unlock()
		return nil
	}
	policy := evt.Autoscaling
	desired := autoscalingDesiredReplicas(report.InFlight, policy)
	now := time.Now().UTC()
	if desired < evt.Replicas && policy.CooldownSeconds > 0 {
		if last := a.lastScale[report.ServiceID]; !last.IsZero() && now.Sub(last) < time.Duration(policy.CooldownSeconds)*time.Second {
			a.mu.Unlock()
			return nil
		}
	}
	if desired == evt.Replicas {
		a.mu.Unlock()
		return nil
	}
	evt.Replicas = desired
	evt.EventType = "upsert"
	body, err := json.Marshal(evt)
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: encode autoscaling change for %s: %w", report.ServiceID, err)
	}
	if a.reconciler.statusPublisher == nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: cannot publish autoscaling change: message publisher is nil")
	}
	if err := a.reconciler.statusPublisher.Publish(ctx, mq.DefaultSubjects().InferServiceChanges, body, nil); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("controller: publish autoscaling change for %s: %w", report.ServiceID, err)
	}
	a.events[report.ServiceID] = evt
	a.lastScale[report.ServiceID] = now
	a.mu.Unlock()

	logger.S().Infow("controller: autoscaling desired replicas updated",
		"service_id", report.ServiceID, "in_flight", report.InFlight,
		"target_concurrency", policy.TargetConcurrency, "desired_replicas", desired)
	return nil
}

func autoscalingDesiredReplicas(inFlight int, policy *autoscalingPolicy) int {
	if policy == nil || !policy.Enabled {
		return 0
	}
	if inFlight < 0 {
		inFlight = 0
	}
	if policy.ScaleToZero && inFlight == 0 {
		return 0
	}
	target := policy.TargetConcurrency
	if target < 1 {
		target = 1
	}
	desired := 0
	if inFlight > 0 {
		desired = 1 + (inFlight-1)/target
	}
	if desired < policy.MinReplicas {
		desired = policy.MinReplicas
	}
	if policy.MaxReplicas > 0 && desired > policy.MaxReplicas {
		desired = policy.MaxReplicas
	}
	return desired
}

// RunAutoscaling publishes periodic observed replica/concurrency status for
// services in the autoscaler's working set. It is a best-effort observer: a
// transient Kubernetes or MQ failure is logged and retried on the next tick.
func (r *k8sReconciler) RunAutoscaling(ctx context.Context) {
	if r.autoscaler == nil {
		return
	}
	r.autoscaler.run(ctx)
}

func (a *runtimeAutoscaler) run(ctx context.Context) {
	ticker := time.NewTicker(autoscalingStatusInterval)
	defer ticker.Stop()
	a.publishStatuses(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.publishStatuses(ctx)
		}
	}
}

func (a *runtimeAutoscaler) publishStatuses(ctx context.Context) {
	a.mu.RLock()
	events := make([]changeEvent, 0, len(a.events))
	concurrency := make(map[string]int, len(a.inFlight))
	lastScale := make(map[string]time.Time, len(a.lastScale))
	for id, evt := range a.events {
		events = append(events, evt)
		concurrency[id] = a.inFlight[id]
		lastScale[id] = a.lastScale[id]
	}
	a.mu.RUnlock()

	for _, evt := range events {
		if err := ctx.Err(); err != nil {
			return
		}
		current := a.reconciler.readyReplicaCount(ctx, evt)
		status := &autoscalingStatus{
			CurrentReplicas:    current,
			DesiredReplicas:    evt.Replicas,
			CurrentConcurrency: concurrency[evt.ServiceID],
			TargetConcurrency:  evt.Autoscaling.TargetConcurrency,
			State:              "steady",
		}
		if current != evt.Replicas {
			status.State = "scaling"
		}
		if evt.Replicas == 0 && current == 0 {
			status.State = "scaled-to-zero"
		}
		if !lastScale[evt.ServiceID].IsZero() {
			status.LastScalingEventAt = lastScale[evt.ServiceID].Format(time.RFC3339)
		}
		if err := a.reconciler.publishStatusWithAutoscaling(ctx, evt.ServiceID, "running",
			[]string{a.reconciler.endpointForEvent(evt)}, nil, status); err != nil {
			logger.S().Warnw("controller: publish autoscaling observation failed", "service_id", evt.ServiceID, "err", err)
		}
	}
}
