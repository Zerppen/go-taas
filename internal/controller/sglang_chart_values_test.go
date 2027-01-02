package controller

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestChartDefaultSGLangRouterArgsAreValid guards the chart default that
// feeds configOverrides.controller.sglangRouterArgs. The controller owns
// --host/--port and rejects them; a default containing one makes every
// controller pod crash at startup (caught during a live upgrade).
func TestChartDefaultSGLangRouterArgsAreValid(t *testing.T) {
	data, err := os.ReadFile("../../deploy/helm/go-taas/values.yaml")
	require.NoError(t, err)
	var values struct {
		ConfigOverrides struct {
			Controller struct {
				SGLangRouterArgs []string `yaml:"sglangRouterArgs"`
			} `yaml:"controller"`
		} `yaml:"configOverrides"`
	}
	require.NoError(t, yaml.Unmarshal(data, &values))
	require.NoError(t, validateSGLangRouterArgs(values.ConfigOverrides.Controller.SGLangRouterArgs))
}
