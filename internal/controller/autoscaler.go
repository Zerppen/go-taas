package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	pending    map[string]int
}

func newRuntimeAutoscaler(r *k8sReconciler) *runtimeAutoscaler {
	return &runtimeAutoscaler{
		reconciler: r,
		events:     make(map[string]changeEvent),
		inFlight:   make(map[string]int),
		lastScale:  make(map[string]time.Time),
		pending:    make(map[string]int),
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
		delete(a.pending, evt.ServiceID)
		return
	}
	if pending, ok := a.pending[evt.ServiceID]; ok && pending == autoscalingEventReplicas(evt) {
		a.lastScale[evt.ServiceID] = time.Now().UTC()
		delete(a.pending, evt.ServiceID)
	}
	a.events[evt.ServiceID] = evt
}

func (a *runtimeAutoscaler) reject(evt changeEvent) {
	if a == nil || evt.ServiceID == "" {
		return
	}
	a.mu.Lock()
	if pending, ok := a.pending[evt.ServiceID]; ok && pending == autoscalingEventReplicas(evt) {
		delete(a.pending, evt.ServiceID)
	}
	a.mu.Unlock()
}

func autoscalingEventReplicas(evt changeEvent) int {
	if isSGLangNativePD(evt) {
		return evt.DecodeReplicas
	}
	return evt.Replicas
}

func (a *runtimeAutoscaler) forget(serviceID string) {
	if a == nil || serviceID == "" {
		return
	}
	a.mu.Lock()
	delete(a.events, serviceID)
	delete(a.inFlight, serviceID)
	delete(a.lastScale, serviceID)
	delete(a.pending, serviceID)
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
	current, desired := autoscalingTargetReplicas(evt, report.InFlight, policy)
	now := time.Now().UTC()
	if desired < current && policy.CooldownSeconds > 0 {
		if last := a.lastScale[report.ServiceID]; !last.IsZero() && now.Sub(last) < time.Duration(policy.CooldownSeconds)*time.Second {
			a.mu.Unlock()
			return nil
		}
	}
	if pending, ok := a.pending[report.ServiceID]; ok && pending == desired {
		a.mu.Unlock()
		return nil
	}
	if desired == current {
		if _, pending := a.pending[report.ServiceID]; !pending {
			a.mu.Unlock()
			return nil
		}
	}
	// SGLang PD scales logical Decode Engine Groups. Prefill remains at its
	// configured baseline because it serves a different throughput role.
	// Its scale-to-zero semantics are intentionally not enabled yet: a
	// running Prefill fleet with no Decode fleet is not a fully stopped
	// service and must not be reported as scaled-to-zero.
	if isSGLangNativePD(evt) {
		// Keep the generic service-level replica field unchanged. For native
		// PD, DecodeReplicas is the autoscaled logical role count; Replicas
		// does not represent either the Prefill or Decode fleet.
		evt.DecodeReplicas = desired
	} else {
		evt.Replicas = desired
	}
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
	a.pending[report.ServiceID] = desired
	a.mu.Unlock()

	logger.S().Infow("controller: autoscaling desired replicas updated",
		"service_id", report.ServiceID, "in_flight", report.InFlight,
		"target_concurrency", policy.TargetConcurrency, "desired_replicas", desired, "scaled_role", autoscalingRole(evt))
	return nil
}

func autoscalingRole(evt changeEvent) string {
	if isSGLangNativePD(evt) {
		return serveRoleDecode
	}
	return "worker"
}

// autoscalingTargetReplicas returns the currently configured and desired
// logical replica count for the engine's elastic role. vLLM continues to use
// the service-level Replicas field; SGLang PD scales Decode Engine Groups.
func autoscalingTargetReplicas(evt changeEvent, inFlight int, policy *autoscalingPolicy) (current, desired int) {
	if isSGLangNativePD(evt) {
		current = evt.DecodeReplicas
		if current < 1 {
			current = 1
		}
		if policy == nil {
			return current, current
		}
		rolePolicy := *policy
		// A single surviving Prefill fleet is not scale-to-zero. Until the
		// platform can suspend and restore both roles atomically, keep at
		// least one Decode group and never advertise full scale-to-zero.
		rolePolicy.ScaleToZero = false
		if rolePolicy.MinReplicas < 1 {
			rolePolicy.MinReplicas = 1
		}
		desired = autoscalingDesiredReplicas(inFlight, &rolePolicy)
		return current, desired
	}
	current = evt.Replicas
	return current, autoscalingDesiredReplicas(inFlight, policy)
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

// desiredEnginePodCount converts the event's logical replica target into the
// number of physical engine pods observed by readyReplicaCount. Autoscaling
// decisions remain in logical replicas; only status reporting uses this
// physical-pod count so multinode services do not remain stuck in "scaling".
func desiredEnginePodCount(evt changeEvent) int {
	if isSGLangNativePD(evt) {
		pods := int64(0)
		for _, role := range sglangPDServeRoles(evt) {
			pods += int64(role.Replicas) * int64(role.PodGroupSize)
		}
		if pods > int64(^uint(0)>>1) {
			return int(^uint(0) >> 1)
		}
		return int(pods)
	}

	replicas := evt.Replicas
	if replicas < 0 {
		replicas = 0
	}
	podsPerReplica := 1
	if strings.EqualFold(strings.TrimSpace(evt.Topology), "multinode") {
		tp, pp := evt.TensorParallelSize, evt.PipelineParallelSize
		if tp < 1 {
			tp = 1
		}
		if pp < 1 {
			pp = 1
		}
		gpuPerPod := evt.GPUPerPod
		if gpuPerPod < 1 {
			gpuPerPod = 1
		}
		worldSize := tp * pp
		if worldSize >= gpuPerPod && worldSize%gpuPerPod == 0 {
			podsPerReplica = worldSize / gpuPerPod
		}
	}
	if replicas > int(^uint(0)>>1)/podsPerReplica {
		return int(^uint(0) >> 1)
	}
	return replicas * podsPerReplica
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
		desiredReplicas := desiredEnginePodCount(evt)
		var roleStatus map[string]roleAutoscalingStatus
		if isSGLangNativePD(evt) {
			observedRoles, observeErr := a.reconciler.sglangRoleStatus(ctx, evt)
			if observeErr != nil {
				logger.S().Warnw("controller: observe SGLang Engine Groups failed", "service_id", evt.ServiceID, "err", observeErr)
				continue
			}
			roleStatus = observedRoles
		}
		status := &autoscalingStatus{
			CurrentReplicas:    current,
			DesiredReplicas:    desiredReplicas,
			CurrentConcurrency: concurrency[evt.ServiceID],
			TargetConcurrency:  evt.Autoscaling.TargetConcurrency,
			State:              "steady",
			RoleStatus:         roleStatus,
		}
		if current != desiredReplicas {
			status.State = "scaling"
		}
		if desiredReplicas == 0 && current == 0 {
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
