package controller

import (
	"context"
	"testing"
)

type testRuntimeLifecycle struct {
	applied  string
	teardown string
}

func (l *testRuntimeLifecycle) Apply(_ context.Context, evt changeEvent) error {
	l.applied = evt.ServiceID
	return nil
}

func (l *testRuntimeLifecycle) Teardown(_ context.Context, evt changeEvent) error {
	l.teardown = evt.ServiceID
	return nil
}

func (l *testRuntimeLifecycle) EnginePodSelector(_ changeEvent) string { return "test-selector" }
func (l *testRuntimeLifecycle) AwaitEngineReady(_ context.Context, _ changeEvent) error { return nil }
func (l *testRuntimeLifecycle) EndpointForEvent(_ changeEvent) string { return "http://test/v1" }

func TestRuntimeRegistryDispatchesExactEngineTopology(t *testing.T) {
	fallback := &testRuntimeLifecycle{}
	native := &testRuntimeLifecycle{}
	registry := NewRuntimeRegistry(fallback)
	if err := registry.Register("SGLang", "PD", native); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	evt := changeEvent{ServiceID: "svc-1", Image: struct {
		ImageID string `json:"image_id"`
		Reference string `json:"reference"`
		Engine string `json:"engine"`
	}{Engine: "sglang"}, Topology: "pd"}
	if err := registry.Apply(context.Background(), evt); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if native.applied != "svc-1" || fallback.applied != "" {
		t.Fatalf("unexpected adapter dispatch: native=%q fallback=%q", native.applied, fallback.applied)
	}
	if err := registry.Teardown(context.Background(), evt); err != nil {
		t.Fatalf("Teardown() error = %v", err)
	}
	if native.teardown != "svc-1" || fallback.teardown != "" {
		t.Fatalf("unexpected teardown dispatch: native=%q fallback=%q", native.teardown, fallback.teardown)
	}
}

func TestRuntimeRegistryUsesFallback(t *testing.T) {
	fallback := &testRuntimeLifecycle{}
	registry := NewRuntimeRegistry(fallback)
	evt := changeEvent{ServiceID: "svc-2"}
	if err := registry.Apply(context.Background(), evt); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if fallback.applied != "svc-2" {
		t.Fatalf("fallback was not used: got %q", fallback.applied)
	}
}

func TestRuntimeRegistryRejectsUnconstrainedOrNilRegistration(t *testing.T) {
	registry := NewRuntimeRegistry(nil)
	if err := registry.Register("", "", &testRuntimeLifecycle{}); err == nil {
		t.Fatal("Register() accepted an unconstrained key")
	}
	if err := registry.Register("vllm", "", nil); err == nil {
		t.Fatal("Register() accepted a nil adapter")
	}
	if err := registry.Apply(context.Background(), changeEvent{}); err == nil {
		t.Fatal("Apply() succeeded without a matching or fallback adapter")
	}
}

func TestReconcilerRegistersNativeSGLangAndKeepsVLLMFallback(t *testing.T) {
	r := testReconciler()
	r.runtimeRegistry = NewRuntimeRegistry(&legacyRuntimeLifecycle{reconciler: r})
	if err := r.runtimeRegistry.Register("sglang", topologyPD, &sglangNativeRuntime{reconciler: r}); err != nil {
		t.Fatalf("register SGLang runtime: %v", err)
	}

	sglang := sglangPDEvent()
	adapter, err := r.runtimeRegistry.resolve(sglang)
	if err != nil {
		t.Fatalf("resolve SGLang PD: %v", err)
	}
	if _, ok := adapter.(*sglangNativeRuntime); !ok {
		t.Fatalf("SGLang PD resolved to %T, want *sglangNativeRuntime", adapter)
	}

	vllm := testChangeEvent("upsert", "vllm-demo")
	vllm.Image.Engine = "vllm"
	vllm.Topology = topologyPD
	adapter, err = r.runtimeRegistry.resolve(vllm)
	if err != nil {
		t.Fatalf("resolve vLLM: %v", err)
	}
	if _, ok := adapter.(*legacyRuntimeLifecycle); !ok {
		t.Fatalf("vLLM resolved to %T, want legacyRuntimeLifecycle fallback", adapter)
	}
}


func TestSGLangNativeRuntimeUsesDedicatedWorkloadEntryPoint(t *testing.T) {
	r := testReconciler()
	r.runtimeRegistry = NewRuntimeRegistry(&legacyRuntimeLifecycle{reconciler: r})
	if err := r.runtimeRegistry.Register("sglang", topologyPD, &sglangNativeRuntime{reconciler: r}); err != nil {
		t.Fatalf("register SGLang runtime: %v", err)
	}
	if _, err := r.runtimeRegistry.resolve(sglangPDEvent()); err != nil {
		t.Fatalf("resolve SGLang PD runtime: %v", err)
	}
}

