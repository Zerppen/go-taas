package controller

import "testing"

func TestAutoscalingDesiredReplicas(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	cases := []struct {
		name string
		inFlight int
		want int
	}{
		{name: "idle respects minimum", inFlight: 0, want: 1},
		{name: "one replica", inFlight: 1, want: 1},
		{name: "exact target", inFlight: 10, want: 1},
		{name: "rounds up", inFlight: 11, want: 2},
		{name: "caps maximum", inFlight: 1000, want: 8},
		{name: "negative treated as zero", inFlight: -1, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoscalingDesiredReplicas(tc.inFlight, policy); got != tc.want {
				t.Fatalf("autoscalingDesiredReplicas(%d) = %d, want %d", tc.inFlight, got, tc.want)
			}
		})
	}
}

func TestAutoscalingDesiredReplicasScaleToZero(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 0, MaxReplicas: 4, TargetConcurrency: 8, ScaleToZero: true}
	if got := autoscalingDesiredReplicas(0, policy); got != 0 {
		t.Fatalf("idle scale-to-zero = %d, want 0", got)
	}
	if got := autoscalingDesiredReplicas(1, policy); got != 1 {
		t.Fatalf("non-idle scale-to-zero = %d, want 1", got)
	}
}

func TestAutoscalingTargetReplicasUsesSGLangDecodeGroups(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 0, MaxReplicas: 8, TargetConcurrency: 10, ScaleToZero: true}
	evt := sglangPDEvent()
	evt.PrefillReplicas = 2
	evt.DecodeReplicas = 3
	current, desired := autoscalingTargetReplicas(evt, 31, policy)
	if current != 3 || desired != 4 {
		t.Fatalf("SGLang target = (%d,%d), want (3,4)", current, desired)
	}
	current, desired = autoscalingTargetReplicas(evt, 0, policy)
	if current != 3 || desired != 1 {
		t.Fatalf("SGLang idle target = (%d,%d), want (3,1); decode must retain one group until coordinated scale-to-zero exists", current, desired)
	}
	if evt.PrefillReplicas != 2 {
		t.Fatalf("autoscaling target mutated Prefill replicas: %d", evt.PrefillReplicas)
	}
}

func TestAutoscalingTargetReplicasKeepsVLLMServiceReplicas(t *testing.T) {
	policy := &autoscalingPolicy{Enabled: true, MinReplicas: 1, MaxReplicas: 8, TargetConcurrency: 10}
	evt := testChangeEvent("upsert", "vllm-demo")
	evt.Image.Engine = "vllm"
	evt.Replicas = 2
	current, desired := autoscalingTargetReplicas(evt, 21, policy)
	if current != 2 || desired != 3 {
		t.Fatalf("vLLM target = (%d,%d), want (2,3)", current, desired)
	}
}
