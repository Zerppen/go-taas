package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestCardTypeLabelKeyForVendorOperatorModels pins the card-model labels the
// real fleet publishes: MetaX uses metax.com/gpu.product (not the
// metax-tech.com spelling) and Enflame publishes the concrete model in
// enflame.com/gcu.model, separate from the product family.
func TestCardTypeLabelKeyForVendorOperatorModels(t *testing.T) {
	r := &k8sReconciler{clientset: fake.NewSimpleClientset(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{
			Name: "sd102",
			Labels: map[string]string{
				"metax.com/gpu.installed": "true",
				"metax.com/gpu.product":   "MXC500",
			},
		}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{
			Name: "node12",
			Labels: map[string]string{
				"metax.com/gpu.installed": "false",
				"enflame.com/gcu.present": "true",
				"enflame.com/gcu.product": "scorpio",
				"enflame.com/gcu.model":   "S60",
			},
		}},
	)}

	ctx := context.Background()
	assert.Equal(t, "metax.com/gpu.product", r.cardTypeLabelKeyFor(ctx, "MXC500"))
	assert.Equal(t, "enflame.com/gcu.model", r.cardTypeLabelKeyFor(ctx, "S60"))
	assert.Equal(t, map[string]string{"enflame.com/gcu.present": "true"},
		r.vendorNodeSelector(ctx, "enflame"))
}
