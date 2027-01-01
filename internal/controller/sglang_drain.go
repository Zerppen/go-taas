package controller

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
)

const (
	sglangDrainStartedAnnotation = "go-taas.com/drain-started-at"
	sglangDrainSelectorLabel     = "go-taas.com/sglang-drain"
	sglangDrainSelectorValue     = "excluded"
	sglangDrainDiscoverySettle   = 5 * time.Second
	sglangDrainPollInterval      = 2 * time.Second
	sglangDrainTimeout           = 2 * time.Minute
	sglangDrainZeroSamples       = 3
)

// sglangDrainGroupIndex extracts the logical group index from its stable
// discovery Service name. StatefulSet ordinals are groupIndex*PodGroupSize.
func sglangDrainGroupIndex(evt changeEvent, role, serviceName string) (int32, error) {
	prefix := dnsNameWithSuffix(evt.Name, "-sgl-"+role+"-g")
	if !strings.HasPrefix(serviceName, prefix) {
		return 0, fmt.Errorf("unexpected discovery Service name %q for role %s", serviceName, role)
	}
	raw := strings.TrimPrefix(serviceName, prefix)
	group, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || group < 0 {
		return 0, fmt.Errorf("invalid Engine Group index in discovery Service %q", serviceName)
	}
	return int32(group), nil
}

// drainSGLangDiscoveryService removes one logical Engine Group from Kubernetes
// discovery before reducing StatefulSet replicas. The Service itself is kept
// as the durable drain record: its annotation survives controller restarts,
// while its deliberately unmatched selector removes the group from Router
// discovery. Engine running+queued metrics are then sampled until three
// consecutive zero observations are received.
//
// When Prometheus is not configured, preserve the historical immediate-delete
// behavior for existing installations. When it is configured but unavailable,
// fail closed and leave both the Service drain record and StatefulSet intact.
func (r *k8sReconciler) drainSGLangDiscoveryService(
	ctx context.Context,
	evt changeEvent,
	role serveRole,
	serviceName string,
) error {
	services := r.clientset.CoreV1().Services(r.namespace)
	svc, err := services.Get(ctx, serviceName, metav1.GetOptions{})
	if errors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get discovery Service: %w", err)
	}
	if !ownedByService(svc.Labels, evt.ServiceID) {
		return fmt.Errorf("discovery Service is not owned by service %s", evt.ServiceID)
	}

	// Existing installations without a metrics source retain their previous
	// behavior; do not block scale-down on a feature they have not configured.
	if r.sglangMetrics == nil {
		if err := services.Delete(ctx, serviceName, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
			return fmt.Errorf("delete discovery Service: %w", err)
		}
		return nil
	}

	group, err := sglangDrainGroupIndex(evt, role.Name, serviceName)
	if err != nil {
		return err
	}

	startedAt := time.Now().UTC()
	if raw := svc.Annotations[sglangDrainStartedAnnotation]; raw == "" {
		if svc.Annotations == nil {
			svc.Annotations = make(map[string]string)
		}
		svc.Annotations[sglangDrainStartedAnnotation] = startedAt.Format(time.RFC3339Nano)
		svc.Spec.Selector = map[string]string{sglangDrainSelectorLabel: sglangDrainSelectorValue}
		if _, err := services.Update(ctx, svc, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("mark discovery Service as draining: %w", err)
		}
	} else {
		startedAt, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return fmt.Errorf("invalid drain timestamp on Service %s: %w", serviceName, err)
		}
	}

	// Kubernetes EndpointSlice and Router informer updates are asynchronous.
	// Allow a bounded propagation window before trusting the engine's idle
	// samples. The engine metrics remain scrapeable because the Pods stay up.
	settleUntil := startedAt.Add(sglangDrainDiscoverySettle)
	if wait := time.Until(settleUntil); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}

	drainCtx, cancel := context.WithTimeout(ctx, sglangDrainTimeout)
	defer cancel()
	ticker := time.NewTicker(sglangDrainPollInterval)
	defer ticker.Stop()
	zeroSamples := 0
	var lastErr error
	for {
		load, sampleErr := r.sglangMetrics.engineGroupLoad(drainCtx, r.clientset, r.namespace, evt, role, group)
		if sampleErr != nil {
			lastErr = sampleErr
			zeroSamples = 0
		} else if load == 0 {
			zeroSamples++
			if zeroSamples >= sglangDrainZeroSamples {
				if err := services.Delete(ctx, serviceName, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
					return fmt.Errorf("delete drained discovery Service: %w", err)
				}
				return nil
			}
		} else {
			zeroSamples = 0
			lastErr = nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-drainCtx.Done():
			if lastErr != nil {
				return fmt.Errorf("Engine Group %d did not produce trustworthy drain metrics before timeout: %w", group, lastErr)
			}
			return fmt.Errorf("Engine Group %d did not drain within %s", group, sglangDrainTimeout)
		case <-ticker.C:
		}
	}
}

// engineGroupLoad observes exactly one rank-zero Pod. A logical Engine Group
// may contain multiple TP/PP ranks, but counting every rank would multiply the
// same request load and could never establish a correct drain condition.
func (p *sglangPrometheusMetrics) engineGroupLoad(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace string,
	evt changeEvent,
	role serveRole,
	group int32,
) (int, error) {
	if p == nil {
		return 0, fmt.Errorf("Prometheus metrics source is not configured")
	}
	if namespace == "" {
		namespace = p.namespace
	}
	if namespace == "" {
		return 0, fmt.Errorf("inference namespace is empty")
	}
	if role.PodGroupSize < 1 || group < 0 || group >= 100 {
		return 0, fmt.Errorf("invalid SGLang %s Engine Group %d topology", role.Name, group)
	}

	selector := labels.Set{
		labelServiceID: evt.ServiceID,
		"go-taas.com/component": sglangEngineComponent,
		"go-taas.com/role": role.Name,
	}.AsSelector().String()
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return 0, fmt.Errorf("list SGLang %s Pods: %w", role.Name, err)
	}
	leaderName := sglangStatefulSetName(evt, role.Name) + "-" + strconv.Itoa(int(group*role.PodGroupSize))
	leaderReady := false
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Name == leaderName && pod.DeletionTimestamp == nil && podReady(pod) {
			leaderReady = true
			break
		}
	}
	if !leaderReady {
		return 0, fmt.Errorf("SGLang %s Engine Group %d leader Pod %s is not ready", role.Name, group, leaderName)
	}

	podMatcher := fmt.Sprintf("namespace=%q,pod=%q", namespace, leaderName)
	freshPerPod := func(metric string) string {
		selector := metric + "{" + podMatcher + "}"
		fresh := fmt.Sprintf("%s and (time() - timestamp(%s) < %d)",
			selector, selector, int(sglangMetricFreshness.Seconds()))
		return fmt.Sprintf("max by (pod) (%s)", fresh)
	}
	perPod := freshPerPod(sglangQueueMetric) + " + " + freshPerPod(sglangRunningMetric)
	sum, found, err := p.queryScalar(ctx, "sum("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("SGLang %s Engine Group %d running/queued metrics are missing or stale", role.Name, group)
	}
	count, countFound, err := p.queryScalar(ctx, "count("+perPod+")")
	if err != nil {
		return 0, err
	}
	if !countFound || int(count) != 1 {
		return 0, fmt.Errorf("SGLang %s Engine Group %d metrics incomplete: got %.0f series, want 1", role.Name, group, count)
	}
	if math.IsNaN(sum) || math.IsInf(sum, 0) || sum < 0 {
		return 0, fmt.Errorf("SGLang %s Engine Group %d load is invalid: %v", role.Name, group, sum)
	}
	return int(math.Ceil(sum)), nil
}
