package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/go-taas/go-taas/pkg/accelerator"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
)

// Accelerator vendor labels (AD3). The vendor set is closed.
const (
	labelAcceleratorVendor = "go-taas.com/accelerator"
	// fallbackAcceleratorLabel is the vendor label convention some
	// clusters already carry (GPU operator / platform teams set
	// gpu-vendor=nvidia). The controller prefers the documented
	// go-taas.com/accelerator label and falls back to this one when no
	// node carries it, so inference pods are schedulable on either.
	fallbackAcceleratorLabel = "gpu-vendor"
	labelDriverVersion       = "go-taas.com/driver-version"
	labelDevicePlugin        = "go-taas.com/device-plugin"
)

// inventoryNode is one node's raw signals in the published snapshot
// (feature #18, Section 4.1). The accelerator service computes the
// composite health from these raw signals (AD2).
type inventoryNode struct {
	NodeID            string         `json:"node_id"`
	Name              string         `json:"name"`
	Vendor            string         `json:"vendor"`
	CardTypes         []string       `json:"card_types"`
	GPUsAllocated     int64          `json:"gpus_allocated"`
	GPUsFree          int64          `json:"gpus_free"`
	DriverVersion     string         `json:"driver_version"`
	DevicePluginState string         `json:"device_plugin_state"`
	Readiness         string         `json:"readiness"`
	GPUs              []inventoryGPU `json:"gpus"`
	// PhysicalCards and the VGPUSlots pair are the vGPU-slicing
	// projection: the HAMi register annotation is the card truth, while
	// nvidia.com/gpu on such a node counts vGPU slots, not cards.
	PhysicalCards      int64 `json:"physical_cards,omitempty"`
	VGPUSlicing        bool  `json:"vgpu_slicing,omitempty"`
	VGPUSlotsTotal     int64 `json:"vgpu_slots_total,omitempty"`
	VGPUSlotsAllocated int64 `json:"vgpu_slots_allocated,omitempty"`
	// Labels carries the accelerator-relevant node labels the detail page
	// shows; NodeLabels carries every node label, which is what a vGPU
	// pool's selector may match (HAMi's own opt-in label is gpu=on).
	Labels     map[string]string   `json:"labels"`
	NodeLabels map[string]string   `json:"node_labels"`
	Taints     []string            `json:"taints"`
	Resources  []inventoryResource `json:"resources"`
}

// inventoryGPU is one GPU's raw signal.
type inventoryGPU struct {
	Index     int64  `json:"index"`
	Model     string `json:"model"`
	Allocated bool   `json:"allocated"`
	Free      bool   `json:"free"`
	Note      string `json:"note"`
	// MemoryMib and SlotsTotal come from the HAMi register; they are the
	// per-card capacity a vGPU page can show in a structured way.
	MemoryMib  int64  `json:"memory_mib,omitempty"`
	SlotsTotal int64  `json:"slots_total,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Healthy    bool   `json:"healthy,omitempty"`
}

// hamiRegisterAnnotation is the node annotation HAMi's device plugin
// rewrites every registration round with the physical cards it found:
// one JSON object per card with its index, model, memory and health.
// It is the only per-card source on a HAMi-managed node — after slicing
// the node's nvidia.com/gpu allocatable counts vGPU units, not cards.
const hamiRegisterAnnotation = "hami.io/node-nvidia-register"

// hamiRegisterAnnotations lists the per-vendor registration annotations
// HAMi's device plugin writes. NVIDIA comes first because its parser is the
// documented one; a node carries exactly one of them.
var hamiRegisterAnnotations = []string{
	hamiRegisterAnnotation,
	"hami.io/node-amd-register",
	"hami.io/node-cambricon-register",
	"hami.io/node-iluvatar-register",
	"hami.io/node-metax-register",
	"hami.io/node-huawei-register",
	"hami.io/node-biren-register",
	"hami.io/node-hygon-register",
	"hami.io/node-mthreads-register",
	"hami.io/node-kunlunxin-register",
	"hami.io/node-enflame-register",
}

// hamiDevice is one card in the HAMi registration annotation.
type hamiDevice struct {
	ID      string `json:"id"`
	Index   int64  `json:"index"`
	Count   int64  `json:"count"`
	DevMem  int64  `json:"devmem"`
	DevCore int64  `json:"devcore"`
	Type    string `json:"type"`
	Mode    string `json:"mode"`
	Health  bool   `json:"health"`
}

// hamiGPUs parses the HAMi registration annotation into per-card
// inventory entries. A node without the annotation yields none.
func hamiGPUs(annotations map[string]string) []inventoryGPU {
	for _, key := range hamiRegisterAnnotations {
		raw, ok := annotations[key]
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		var devices []hamiDevice
		if err := json.Unmarshal([]byte(raw), &devices); err != nil {
			continue
		}
		out := make([]inventoryGPU, 0, len(devices))
		for _, d := range devices {
			// Card health is not allocation: HAMi publishes the physical
			// cards, and slice allocation is a node-level count.
			out = append(out, inventoryGPU{
				Index:      d.Index,
				Model:      d.Type,
				Free:       d.Health,
				Healthy:    d.Health,
				MemoryMib:  d.DevMem,
				SlotsTotal: d.Count,
				Mode:       d.Mode,
				Note:       fmt.Sprintf("%d MiB, %d vGPU slots", d.DevMem, d.Count),
			})
		}
		return out
	}
	return nil
}

// inventoryResource is one card type's allocatable vs allocated.
type inventoryResource struct {
	CardType    string `json:"card_type"`
	Allocatable int64  `json:"allocatable"`
	Allocated   int64  `json:"allocated"`
}

// inventorySnapshot is the full fleet snapshot published on
// accelerator.inventory (AD1).
type inventorySnapshot struct {
	Nodes      []inventoryNode `json:"nodes"`
	ReportedAt time.Time       `json:"reported_at"`
}

// InventoryCollector lists compute nodes on an interval and publishes a
// full accelerator snapshot to the MQ (feature #18, Section 4.1). It is
// best-effort telemetry, not a reconcile: transient Kubernetes API
// errors are logged and the loop retries on the next tick.
type InventoryCollector struct {
	clientset kubernetes.Interface
	publisher mq.Client
	interval  time.Duration
}

// NewInventoryCollector builds an InventoryCollector over a clientset
// and a publish-capable MQ client.
func NewInventoryCollector(clientset kubernetes.Interface, publisher mq.Client, interval time.Duration) *InventoryCollector {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &InventoryCollector{clientset: clientset, publisher: publisher, interval: interval}
}

// Run collects and publishes the full snapshot on the interval until ctx
// is cancelled.
func (c *InventoryCollector) Run(ctx context.Context) {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	// Publish once immediately so the cache is populated without
	// waiting a full interval.
	c.collectAndPublish(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collectAndPublish(ctx)
		}
	}
}

// collectAndPublish lists nodes, computes the raw signals and publishes
// the full snapshot. Errors are logged; the loop retries on the next
// tick.
func (c *InventoryCollector) collectAndPublish(ctx context.Context) {
	nodes, err := c.listNodes(ctx)
	if err != nil {
		logger.S().Warnw("controller: accelerator inventory collection failed",
			"err", err)
		return
	}
	snap := inventorySnapshot{Nodes: nodes, ReportedAt: time.Now().UTC()}
	body, err := json.Marshal(snap)
	if err != nil {
		logger.S().Warnw("controller: marshal inventory snapshot failed", "err", err)
		return
	}
	if err := c.publisher.Publish(ctx, mq.DefaultSubjects().AcceleratorInventory, body, nil); err != nil {
		logger.S().Warnw("controller: publish inventory snapshot failed", "err", err)
		return
	}
	logger.S().Infow("controller: accelerator inventory snapshot published",
		"nodes", len(nodes))
}

// listNodes lists all nodes and computes the raw signals per node.
func (c *InventoryCollector) listNodes(ctx context.Context) ([]inventoryNode, error) {
	list, err := c.clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	// Allocation comes from the pods on each node. One cluster-wide list is
	// cheaper than a query per node, and the pod count on a GPU fleet is
	// small.
	allocated, err := c.allocatedByNode(ctx)
	if err != nil {
		// Telemetry only: a failed pod list must not drop the whole
		// snapshot, and reporting 0 allocated is visibly wrong rather than
		// silently plausible.
		logger.S().Warnw("controller: list pods for accelerator allocation failed", "err", err)
		allocated = nil
	}
	nodes := make([]inventoryNode, 0, len(list.Items))
	for i := range list.Items {
		n := &list.Items[i]
		nodes = append(nodes, nodeToInventory(n, allocated[n.Name]))
	}
	return nodes, nil
}

// allocatedByNode sums each node's accelerator requests across the pods it
// hosts, keyed by node name and then by resource name.
//
// Finished pods are skipped: a Succeeded/Failed pod has released its devices,
// so counting it would report capacity as used forever.
func (c *InventoryCollector) allocatedByNode(ctx context.Context) (map[string]map[corev1.ResourceName]int64, error) {
	pods, err := c.clientset.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make(map[string]map[corev1.ResourceName]int64, len(pods.Items))
	for i := range pods.Items {
		p := &pods.Items[i]
		nodeName := p.Spec.NodeName
		if nodeName == "" {
			continue // unscheduled: nothing is reserved on a node yet
		}
		switch p.Status.Phase {
		case corev1.PodSucceeded, corev1.PodFailed:
			continue
		}
		for _, ctr := range p.Spec.Containers {
			for name, qty := range requestedAccelerators(ctr.Resources) {
				if out[nodeName] == nil {
					out[nodeName] = map[corev1.ResourceName]int64{}
				}
				out[nodeName][name] += qty
			}
		}
	}
	return out, nil
}

// requestedAccelerators returns a container's accelerator requests, treating
// an extended resource set only in limits as a request (the Kubernetes
// convention: an extended resource with a limit and no request is requested
// at the limit).
func requestedAccelerators(res corev1.ResourceRequirements) map[corev1.ResourceName]int64 {
	out := map[corev1.ResourceName]int64{}
	for name, qty := range res.Limits {
		if _, ok := cardTypeFromResource(name); ok {
			out[name] = qty.Value()
		}
	}
	for name, qty := range res.Requests {
		if _, ok := cardTypeFromResource(name); ok {
			out[name] = qty.Value()
		}
	}
	return out
}

// nodeToInventory computes the raw signals for one node (Section 4.1).
func nodeToInventory(n *corev1.Node, allocated map[corev1.ResourceName]int64) inventoryNode {
	labels := n.Labels
	vendor := vendorFromNode(n)
	readiness := readinessFromNode(n)
	driverVersion := driverVersionFromNode(labels)
	devicePlugin := devicePluginFromNode(n, labels)

	// The card type is the card model (nvidia.com/gpu.product =
	// NVIDIA-GeForce-RTX-4090, amd.com/gpu.product-name = Instinct MI300X,
	// ...), not the device-plugin resource family ("gpu"): the compatibility
	// matrix and the deploy form are keyed by card type, and "gpu" cannot
	// tell an A800 from a 4090.
	//
	// The model is resolved per resource, not once per node: a rack may mix
	// card types, and Huawei/Kunlunxin encode the model in the resource name
	// while AMD/Intel/NVIDIA publish it as a label.
	cardTypes := []string{}
	seenCardType := map[string]bool{}
	resources := []inventoryResource{}
	var gpusAllocated, gpusFree int64
	// Enflame GCushare and MetaX sGPU expose slicing resources alongside a
	// whole-card resource. Their capacity/device annotations are the
	// physical-card truth (the equivalent of HAMi's register annotation), so
	// the projection is built from them instead of treating the slice
	// resource count as physical cards.
	var enflameSplit *enflameSplitProjection
	if vendor == "enflame" {
		enflameSplit = enflameSplitProjectionFromNode(n, labels, allocated)
	}
	var metaxSplit *metaxSplitProjection
	if vendor == "metax" {
		metaxSplit = metaxSplitProjectionFromNode(n, labels, allocated)
	}
	if metaxSplit != nil {
		cardTypes = append(cardTypes, metaxSplit.cardType)
		resources = append(resources, inventoryResource{
			CardType:    metaxSplit.cardType,
			Allocatable: metaxSplit.slotsTotal,
			Allocated:   metaxSplit.slotsAllocated,
		})
		gpusAllocated = metaxSplit.slotsAllocated
		gpusFree = metaxSplit.slotsTotal - metaxSplit.slotsAllocated
	} else if enflameSplit != nil {
		cardTypes = append(cardTypes, enflameSplit.cardType)
		resources = append(resources, inventoryResource{
			CardType:    enflameSplit.cardType,
			Allocatable: enflameSplit.slotsTotal,
			Allocated:   enflameSplit.slotsAllocated,
		})
		gpusAllocated = enflameSplit.slotsAllocated
		gpusFree = enflameSplit.slotsTotal - enflameSplit.slotsAllocated
	} else {
		// Enflame keeps its old enflame-tech.com/gcu resource name on nodes
		// that also expose the canonical enflame.com/gcu. Both count the
		// same physical cards, so counting the legacy alias would double the
		// node's cards (8 -> 16 on an S60 node).
		skipEnflameLegacy := hasPositiveEnflameCanonical(n.Status.Allocatable)
		for name, qty := range n.Status.Allocatable {
			if skipEnflameLegacy && string(name) == "enflame-tech.com/gcu" {
				continue
			}
			resourceVendor, family, ok := accelerator.ClassifyResource(name)
			if !ok {
				continue
			}
			allocatable := qty.Value()
			// A zero allocatable means the device plugin has not registered the
			// cards. Reporting a zero-card row only adds noise; the physical
			// fallback below reports the cards that are actually present.
			if allocatable <= 0 {
				continue
			}
			cardType := cardTypeForResource(resourceVendor, family, name, labels, n.Annotations)
			used := allocated[name]
			// A node can carry the same card type in more than one resource
			// family (and a snapshot can carry both a card and a MIG
			// resource); the card type is reported once.
			if !seenCardType[cardType] {
				seenCardType[cardType] = true
				cardTypes = append(cardTypes, cardType)
			}
			resources = append(resources, inventoryResource{
				CardType: cardType, Allocatable: allocatable, Allocated: used,
			})
			gpusAllocated += used
			gpusFree += allocatable - used
		}

		// The device plugin can be absent or crash-looping while the GPU
		// operator still labels the node with its card model and card count.
		// Without this fallback such a node reads as a CPU node and disappears
		// from the fleet view, so an operator cannot see the hardware that
		// needs fixing. The card is reported with its physical count and the
		// node's device-plugin state is degraded, so it is not advertised as
		// schedulable capacity.
		if len(resources) == 0 {
			if cardType := accelerator.CardModelFromLabels(vendor, labels); cardType != "" {
				if count := accelerator.CardCountFromLabels(vendor, labels); count > 0 {
					cardTypes = append(cardTypes, cardType)
					resources = append(resources, inventoryResource{
						CardType: cardType, Allocatable: count,
					})
					gpusFree += count
				}
			}
		}
	}

	taints := make([]string, 0, len(n.Spec.Taints))
	for _, t := range n.Spec.Taints {
		taints = append(taints, t.Key+"="+t.Value+":"+string(t.Effect))
	}

	var cards []inventoryGPU
	switch {
	case metaxSplit != nil:
		cards = metaxSplit.cards
	case enflameSplit != nil:
		cards = enflameSplit.cards
	case accelerator.HAMIOptIn(labels):
		// HAMi's register annotation is only card truth while the node is
		// opted into HAMi's device plugin (gpu=on). Removing that label
		// removes the plugin; an annotation left behind is stale and must
		// not keep the node in the vGPU-slicing capacity strip.
		cards = hamiGPUs(n.Annotations)
	}
	node := inventoryNode{
		NodeID:            string(n.UID),
		Name:              n.Name,
		Vendor:            vendor,
		CardTypes:         cardTypes,
		GPUsAllocated:     gpusAllocated,
		GPUsFree:          gpusFree,
		DriverVersion:     driverVersion,
		DevicePluginState: devicePlugin,
		Readiness:         readiness,
		GPUs:              cards,
		Labels:            acceleratorLabels(labels),
		NodeLabels:        labels,
		Taints:            taints,
		Resources:         resources,
	}
	// A vGPU-slicing node's resource count is slots, not cards. HAMi's
	// register annotation and the vendor capacity/device annotations are the
	// physical-card truth; the scheduler's slot usage is the accelerator
	// requests on the node.
	if metaxSplit != nil {
		node.VGPUSlicing = true
		node.PhysicalCards = int64(len(cards))
		node.VGPUSlotsTotal = metaxSplit.slotsTotal
		node.VGPUSlotsAllocated = metaxSplit.slotsAllocated
	} else if enflameSplit != nil {
		node.VGPUSlicing = true
		node.PhysicalCards = int64(len(cards))
		node.VGPUSlotsTotal = enflameSplit.slotsTotal
		node.VGPUSlotsAllocated = enflameSplit.slotsAllocated
	} else if len(cards) > 0 {
		node.VGPUSlicing = true
		node.PhysicalCards = int64(len(cards))
		for _, card := range cards {
			node.VGPUSlotsTotal += card.SlotsTotal
		}
		node.VGPUSlotsAllocated = gpusAllocated
		if node.VGPUSlotsTotal > 0 && node.VGPUSlotsAllocated > node.VGPUSlotsTotal {
			node.VGPUSlotsAllocated = node.VGPUSlotsTotal
		}
	}
	return node
}

// enflameSplitProjection is the Enflame GCushare vGPU projection derived
// from the operator's per-card capacity annotations.
type enflameSplitProjection struct {
	cardType       string
	cards          []inventoryGPU
	slotsTotal     int64
	slotsAllocated int64
}

// enflameSplitProjectionFromNode returns the projection for an Enflame node
// whose GCushare capability is enabled. DRS is the current partition mode
// (profile slices); shared-gcu is the older soft-sharing mode and is used
// only when the node does not advertise DRS.
func enflameSplitProjectionFromNode(n *corev1.Node, labels map[string]string, allocated map[corev1.ResourceName]int64) *enflameSplitProjection {
	if !strings.EqualFold(strings.TrimSpace(labels["enflame.com/gcushare"]), "true") {
		return nil
	}
	cardType := accelerator.CardModelFromLabels("enflame", labels)
	if cardType == "" {
		cardType = "gcu"
	}
	memoryMib := int64Label(labels["enflame.com/gcu.memory"])
	cardCount := accelerator.CardCountFromLabels("enflame", labels)

	// DRS first: it is the hard-partition mode the GCU operator and HAMi
	// currently schedule. The capacity annotation carries each card's
	// profile-slice capacity.
	drsDevices := parseEnflameDRSDevices(n.Annotations["enflame.com/gcu-drs-capacity"])
	if len(drsDevices) == 0 {
		drsResource := n.Status.Allocatable[corev1.ResourceName("enflame.com/drs-gcu")]
		drsDevices = fallbackEnflameDevices(
			drsResource.Value(),
			cardCount,
		)
	}
	if len(drsDevices) > 0 {
		return newEnflameSplitProjection(
			cardType, "drs", "enflame.com/drs-gcu", memoryMib, drsDevices, allocated,
		)
	}

	sharedDevices := parseEnflameSharedDevices(n.Annotations["enflame.com/gcu-shared-capacity"])
	if len(sharedDevices) == 0 {
		sharedResource := n.Status.Allocatable[corev1.ResourceName("enflame.com/shared-gcu")]
		sharedDevices = fallbackEnflameDevices(
			sharedResource.Value(),
			cardCount,
		)
	}
	if len(sharedDevices) > 0 {
		return newEnflameSplitProjection(
			cardType, "shared", "enflame.com/shared-gcu", memoryMib, sharedDevices, allocated,
		)
	}
	return nil
}

type enflameGPUDevice struct {
	index    int64
	capacity int64
}

func newEnflameSplitProjection(cardType, mode, resourceName string, memoryMib int64, devices []enflameGPUDevice, allocated map[corev1.ResourceName]int64) *enflameSplitProjection {
	out := &enflameSplitProjection{cardType: cardType}
	for _, d := range devices {
		out.slotsTotal += d.capacity
		out.cards = append(out.cards, inventoryGPU{
			Index:      d.index,
			Model:      cardType,
			Free:       true,
			Healthy:    true,
			MemoryMib:  memoryMib,
			SlotsTotal: d.capacity,
			Mode:       mode,
			Note:       fmt.Sprintf("%d MiB, %d %s slices", memoryMib, d.capacity, mode),
		})
	}
	out.slotsAllocated = allocated[corev1.ResourceName(resourceName)]
	if out.slotsAllocated < 0 {
		out.slotsAllocated = 0
	}
	if out.slotsAllocated > out.slotsTotal {
		out.slotsAllocated = out.slotsTotal
	}
	return out
}

// parseEnflameDRSDevices parses enflame.com/gcu-drs-capacity:
// {"devices":[{"index":"0","capacity":6}],"profiles":{...}}.
func parseEnflameDRSDevices(raw string) []enflameGPUDevice {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var spec struct {
		Devices []struct {
			Index    any `json:"index"`
			Capacity any `json:"capacity"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return nil
	}
	out := make([]enflameGPUDevice, 0, len(spec.Devices))
	for i, d := range spec.Devices {
		capacity, ok := anyInt64(d.Capacity)
		if !ok || capacity <= 0 {
			continue
		}
		index, ok := anyInt64(d.Index)
		if !ok {
			index = int64(i)
		}
		out = append(out, enflameGPUDevice{index: index, capacity: capacity})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].index < out[j].index })
	return out
}

// parseEnflameSharedDevices parses enflame.com/gcu-shared-capacity:
// {"0":100,...,"7":100}, keyed by physical card index.
func parseEnflameSharedDevices(raw string) []enflameGPUDevice {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var capacities map[string]any
	if err := json.Unmarshal([]byte(raw), &capacities); err != nil {
		return nil
	}
	out := make([]enflameGPUDevice, 0, len(capacities))
	for key, value := range capacities {
		index, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if err != nil {
			continue
		}
		capacity, ok := anyInt64(value)
		if !ok || capacity <= 0 {
			continue
		}
		out = append(out, enflameGPUDevice{index: index, capacity: capacity})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].index < out[j].index })
	return out
}

// fallbackEnflameDevices derives an even per-card capacity when the
// operator publishes the slice resource but not the capacity annotation.
func fallbackEnflameDevices(resourceAllocatable, cardCount int64) []enflameGPUDevice {
	if resourceAllocatable <= 0 || cardCount <= 0 || resourceAllocatable < cardCount {
		return nil
	}
	perCard := resourceAllocatable / cardCount
	if perCard <= 0 {
		return nil
	}
	out := make([]enflameGPUDevice, 0, cardCount)
	for i := int64(0); i < cardCount; i++ {
		out = append(out, enflameGPUDevice{index: i, capacity: perCard})
	}
	return out
}

// metaxSplitProjection is the MetaX sGPU/vGPU projection. The device-plugin
// annotation lists the physical cards and how many virtual devices each can
// host; the metax-tech.com/sgpu resource counts those virtual devices.
type metaxSplitProjection struct {
	cardType       string
	cards          []inventoryGPU
	slotsTotal     int64
	slotsAllocated int64
}

// metaxSplitProjectionFromNode returns the projection for a MetaX node in
// vGPU mode. A node in whole-card mode advertises metax.com/gpu instead and
// keeps the generic card projection.
func metaxSplitProjectionFromNode(n *corev1.Node, labels map[string]string, allocated map[corev1.ResourceName]int64) *metaxSplitProjection {
	resourceName, mode, slotsAllocatable := metaxVGPUResource(n.Status.Allocatable)
	if resourceName == "" {
		return nil
	}
	cardType := accelerator.CardModelFromLabels("metax", labels)
	if cardType == "" {
		cardType = "gpu"
	}

	devices := parseMetaxGPUDevices(n.Annotations["metax-tech.com/node-gpu-devices"])
	out := &metaxSplitProjection{cardType: cardType}
	for i, d := range devices {
		healthy := true
		if d.Healthy != nil {
			healthy = *d.Healthy
		}
		out.slotsTotal += d.TotalDevCount
		out.cards = append(out.cards, inventoryGPU{
			Index:      int64(i),
			Model:      cardType,
			Free:       healthy,
			Healthy:    healthy,
			MemoryMib:  d.TotalVRam,
			SlotsTotal: d.TotalDevCount,
			Mode:       mode,
			Note:       fmt.Sprintf("%d MiB, %d %s slices", d.TotalVRam, d.TotalDevCount, mode),
		})
	}
	// Older or partially labelled nodes may omit the per-device annotation.
	// Use the operator's card-count label to spread the sgpu capacity across
	// the physical cards; if even that is missing, still report the node as
	// slicing with the resource total and no per-card rows.
	if len(out.cards) == 0 {
		if count := accelerator.CardCountFromLabels("metax", labels); count > 0 && slotsAllocatable > 0 {
			perCard := slotsAllocatable / count
			if perCard > 0 {
				for i := int64(0); i < count; i++ {
					out.slotsTotal += perCard
					out.cards = append(out.cards, inventoryGPU{
						Index:      i,
						Model:      cardType,
						Free:       true,
						Healthy:    true,
						SlotsTotal: perCard,
						Mode:       mode,
						Note:       fmt.Sprintf("%d %s slices", perCard, mode),
					})
				}
			}
		}
	}
	if out.slotsTotal == 0 {
		out.slotsTotal = slotsAllocatable
	}
	out.slotsAllocated = allocated[resourceName]
	if out.slotsAllocated < 0 {
		out.slotsAllocated = 0
	}
	if out.slotsAllocated > out.slotsTotal {
		out.slotsAllocated = out.slotsTotal
	}
	return out
}

// metaxVGPUResource finds the MetaX virtual-device resource on a node and
// returns it with the mode name and allocatable count.
func metaxVGPUResource(allocatable corev1.ResourceList) (corev1.ResourceName, string, int64) {
	for _, candidate := range []struct {
		name corev1.ResourceName
		mode string
	}{
		{name: "metax-tech.com/sgpu", mode: "sgpu"},
		{name: "metax.com/sgpu", mode: "sgpu"},
		{name: "metax-tech.com/vgpu", mode: "vgpu"},
		{name: "metax.com/vgpu", mode: "vgpu"},
	} {
		if qty, ok := allocatable[candidate.name]; ok && qty.Value() > 0 {
			return candidate.name, candidate.mode, qty.Value()
		}
	}
	return "", "", 0
}

type metaxGPUDevice struct {
	BDF           string `json:"bdf"`
	TotalDevCount int64  `json:"totalDevCount"`
	TotalVRam     int64  `json:"totalVRam"`
	Healthy       *bool  `json:"healthy"`
}

// parseMetaxGPUDevices parses metax-tech.com/node-gpu-devices. The
// annotation is the device plugin's per-card truth; its list order is the
// physical card order used by the sGPU scheduler.
func parseMetaxGPUDevices(raw string) []metaxGPUDevice {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var devices []metaxGPUDevice
	if err := json.Unmarshal([]byte(raw), &devices); err != nil {
		return nil
	}
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].BDF == "" || devices[j].BDF == "" {
			return false
		}
		return devices[i].BDF < devices[j].BDF
	})
	return devices
}

func anyInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		return int64(v), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

func int64Label(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// hasPositiveEnflameCanonical reports whether the node advertises a
// canonical Enflame resource that owns the same physical cards as the legacy
// enflame-tech.com/gcu alias.
func hasPositiveEnflameCanonical(allocatable corev1.ResourceList) bool {
	for _, name := range []corev1.ResourceName{
		"enflame.com/gcu",
		"enflame.com/vgcu",
		"enflame.com/drs-gcu",
		"enflame.com/shared-gcu",
	} {
		if qty, ok := allocatable[name]; ok && qty.Value() > 0 {
			return true
		}
	}
	return false
}

// vendorFromNode derives the accelerator vendor (AD3). The explicit
// go-taas.com/accelerator label wins; otherwise the vendor is inferred
// from well-known device-plugin labels and extended resources, so a node
// that only advertises nvidia.com/gpu is classified as nvidia instead of
// "unspecified". A node with no accelerator signal stays "unspecified".
func vendorFromNode(n *corev1.Node) string {
	resources := make(map[corev1.ResourceName]int64, len(n.Status.Allocatable))
	for name, qty := range n.Status.Allocatable {
		resources[name] = qty.Value()
	}
	v := accelerator.DetectVendor(n.Labels, resources)
	if v == "" {
		return "unspecified"
	}
	return v
}

// cardTypeForResource resolves one accelerator resource's card type:
// the vendor's product label first, then HAMi's registration annotation,
// then a model encoded in the resource name, then the device family.
func cardTypeForResource(vendor, family string, name corev1.ResourceName, labels, annotations map[string]string) string {
	if model := accelerator.CardModelFromLabels(vendor, labels); model != "" {
		return model
	}
	if model := accelerator.CardModelFromHAMI(vendor, annotations); model != "" {
		return model
	}
	if model := accelerator.CardModelFromResource(name); model != "" {
		return model
	}
	return family
}

// readinessFromNode derives the node readiness from the Ready condition.
func readinessFromNode(n *corev1.Node) string {
	for _, cond := range n.Status.Conditions {
		if cond.Type != corev1.NodeReady {
			continue
		}
		switch cond.Status {
		case corev1.ConditionTrue:
			return "ready"
		case corev1.ConditionFalse:
			return "not_ready"
		default:
			return "unknown"
		}
	}
	return "unknown"
}

// devicePluginFromNode derives the device-plugin state from the node
// label or the extended-resource allocatable.
func devicePluginFromNode(n *corev1.Node, labels map[string]string) string {
	if v := labels[labelDevicePlugin]; v != "" {
		switch v {
		case "healthy":
			return "healthy"
		case "degraded":
			return "degraded"
		default:
			return "unknown"
		}
	}
	// Fall back: a node with a positive accelerator extended resource and
	// no explicit label is assumed healthy. A registered resource of zero
	// means the device plugin is not advertising cards, which is degraded
	// rather than healthy.
	sawZero := false
	for name, qty := range n.Status.Allocatable {
		if _, ok := cardTypeFromResource(name); !ok {
			continue
		}
		if qty.Value() > 0 {
			return "healthy"
		}
		sawZero = true
	}
	if sawZero {
		return "degraded"
	}
	return "unknown"
}

// driverVersionFromNode returns the node's GPU driver version, or "".
func driverVersionFromNode(labels map[string]string) string {
	return accelerator.DriverVersion(labels)
}

// cardTypeFromResource parses the device-plugin resource family from an
// accelerator extended-resource name (e.g. nvidia.com/gpu -> gpu). It is
// the fallback card type when the vendor publishes no product label, and
// it returns false for non-accelerator resources.
func cardTypeFromResource(name corev1.ResourceName) (string, bool) {
	_, family, ok := accelerator.ClassifyResource(name)
	return family, ok
}

// acceleratorLabels returns the accelerator-relevant node labels: the
// vendor/driver/device-plugin facts the inventory needs, plus every
// platform-owned label (go-taas.com/*). The latter carries the operator's
// own node classification, of which the vGPU pool label
// (go-taas.com/vgpu-pool) is what pool membership is derived from — a
// projection that dropped it would show every pool as empty.
func acceleratorLabels(labels map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range labels {
		if accelerator.SelectableLabel(k) {
			out[k] = v
		}
	}
	return out
}
