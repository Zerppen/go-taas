package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func enflameTestReconciler() *k8sReconciler {
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "node12",
			Labels: map[string]string{
				"enflame.com/gcu.present": "true",
				"enflame.com/gcu.model":   "S60",
			},
			Annotations: map[string]string{
				"enflame.com/gcu-drs-capacity": `{"devices":[` +
					`{"index":"0","capacity":6},{"index":"1","capacity":6},` +
					`{"index":"2","capacity":6},{"index":"3","capacity":6},` +
					`{"index":"4","capacity":6},{"index":"5","capacity":6},` +
					`{"index":"6","capacity":6},{"index":"7","capacity":6}],` +
					`"profiles":{"1g.7gb":"0","3g.23gb":"1","6g.46gb":"2"}}`,
			},
		},
	}
	r := &k8sReconciler{clientset: fake.NewSimpleClientset(node), namespace: reconcileNamespace}
	r.SetScheduling(SchedulerVolcano, "", "", "", "")
	r.SetVGPUConfig("hami.io/gpu-scheduler-policy", "binpack", "hami-scheduler")
	return r
}

// TestEnflameWholeCardPod pins the GCushare whole-card contract: the pod
// requests the full DRS profile of its card (6 slices on S60, from the node
// capacity annotation), and uses HAMi's scheduler because the GCushare device
// plugin consumes the allocation annotations only HAMi writes.
func TestEnflameWholeCardPod(t *testing.T) {
	evt := testChangeEvent("upsert", "demo")
	evt.Accelerator = "enflame"
	evt.AcceleratorType = "S60"
	r := enflameTestReconciler()

	ctx := context.Background()
	spec, _ := r.buildPodTemplate(ctx, evt, serveRole{Name: serveRoleWorker, PodGroupSize: 1})
	require.Len(t, spec.Containers, 1)
	res := spec.Containers[0].Resources
	req := res.Requests[corev1.ResourceName("enflame.com/drs-gcu")]
	lim := res.Limits[corev1.ResourceName("enflame.com/drs-gcu")]
	assert.Equal(t, int64(6), req.Value())
	assert.Equal(t, int64(6), lim.Value())
	assert.Equal(t, "hami-scheduler", spec.SchedulerName)
	assert.Equal(t, "true", spec.NodeSelector["enflame.com/gcu.present"])
	assert.Equal(t, "S60", spec.NodeSelector["enflame.com/gcu.model"])
	require.NotNil(t, spec.RuntimeClassName)
	assert.Equal(t, "enflame", *spec.RuntimeClassName)
	assert.True(t, r.usesHAMiScheduler(evt))
}

// TestEnflameSlicePodRequestsOneDRSUnit keeps a shared Enflame pool request
// on one DRS slice while still routing through HAMi; the full-card multiplier
// must not leak into slice mode.
func TestEnflameSlicePodRequestsOneDRSUnit(t *testing.T) {
	evt := testChangeEvent("upsert", "demo")
	evt.Accelerator = "enflame"
	evt.AcceleratorType = "S60"
	evt.PoolID = "pool-a"
	evt.SliceTemplateID = "small"
	evt.SliceMemoryMiB = 8192
	evt.SliceComputePct = 25
	r := enflameTestReconciler()

	spec, _ := r.buildPodTemplate(context.Background(), evt, serveRole{Name: serveRoleWorker, PodGroupSize: 1})
	res := spec.Containers[0].Resources
	req := res.Requests[corev1.ResourceName("enflame.com/drs-gcu")]
	assert.Equal(t, int64(1), req.Value())
	assert.Equal(t, "hami-scheduler", spec.SchedulerName)
}
