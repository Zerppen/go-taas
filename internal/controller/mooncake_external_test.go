package controller

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func validExternalMooncakeConfig() SGLangMooncakeConfig {
	return SGLangMooncakeConfig{
		Enabled:             true,
		MasterServerAddress: "mooncake-master.mooncake-system.svc:50051",
		MetadataServer:      "http://mooncake-master.mooncake-system.svc:8080/metadata",
		Protocol:            "rdma",
		DeviceName:          "mlx5_0",
		EnableDecodeHiCache: false,
	}
}

func TestExternalMooncakeConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*SGLangMooncakeConfig)
		wantErr string
	}{
		{
			name: "valid RDMA configuration",
		},
		{
			name: "valid TCP configuration",
			modify: func(c *SGLangMooncakeConfig) {
				c.Protocol = "tcp"
				c.DeviceName = ""
			},
		},
		{
			name: "disabled configuration does not require endpoints",
			modify: func(c *SGLangMooncakeConfig) {
				c.Enabled = false
				c.MasterServerAddress = ""
				c.MetadataServer = ""
			},
		},
		{
			name: "missing master endpoint",
			modify: func(c *SGLangMooncakeConfig) {
				c.MasterServerAddress = ""
			},
			wantErr: "masterServerAddress is required",
		},
		{
			name: "invalid master endpoint",
			modify: func(c *SGLangMooncakeConfig) {
				c.MasterServerAddress = "not-a-valid-endpoint"
			},
			wantErr: "invalid Mooncake masterServerAddress",
		},
		{
			name: "missing metadata endpoint",
			modify: func(c *SGLangMooncakeConfig) {
				c.MetadataServer = ""
			},
			wantErr: "metadataServer is required",
		},
		{
			name: "invalid metadata URL",
			modify: func(c *SGLangMooncakeConfig) {
				c.MetadataServer = "mooncake-master:8080/metadata"
			},
			wantErr: "invalid Mooncake metadataServer URL",
		},
		{
			name: "unsupported protocol",
			modify: func(c *SGLangMooncakeConfig) {
				c.Protocol = "nvlink"
			},
			wantErr: "protocol must be rdma or tcp",
		},
		{
			name: "TCP does not accept RDMA device",
			modify: func(c *SGLangMooncakeConfig) {
				c.Protocol = "tcp"
				c.DeviceName = "mlx5_0"
			},
			wantErr: "deviceName is only valid when protocol=rdma",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validExternalMooncakeConfig()
			if tt.modify != nil {
				tt.modify(&cfg)
			}

			err := cfg.validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestExternalMooncakeConfigNormalization(t *testing.T) {
	cfg := SGLangMooncakeConfig{
		Enabled:             true,
		MasterServerAddress: " mooncake-master:50051 ",
		MetadataServer:      " http://mooncake-master:8080/metadata ",
		Protocol:            " RDMA ",
		DeviceName:          " mlx5_0 ",
	}

	normalized := cfg.normalized()

	assert.Equal(t, "mooncake-master:50051", normalized.MasterServerAddress)
	assert.Equal(t, "http://mooncake-master:8080/metadata", normalized.MetadataServer)
	assert.Equal(t, "rdma", normalized.Protocol)
	assert.Equal(t, "mlx5_0", normalized.DeviceName)
}

func TestExternalMooncakeConfigDefaultProtocol(t *testing.T) {
	cfg := SGLangMooncakeConfig{
		Enabled:             true,
		MasterServerAddress: "mooncake-master:50051",
		MetadataServer:      "http://mooncake-master:8080/metadata",
	}

	normalized := cfg.normalized()

	assert.Equal(t, "rdma", normalized.Protocol)
	require.NoError(t, normalized.validate())
}

func TestExternalMooncakeEngineEnvironment(t *testing.T) {
	r := testReconciler()
	r.mooncake = validExternalMooncakeConfig()

	env := r.mooncakeEngineEnv()
	byName := make(map[string]corev1.EnvVar, len(env))

	for _, item := range env {
		byName[item.Name] = item
	}

	require.Contains(t, byName, "MOONCAKE_LOCAL_HOSTNAME")
	require.Contains(t, byName, "MOONCAKE_MASTER")
	require.Contains(t, byName, "MOONCAKE_TE_META_DATA_SERVER")
	require.Contains(t, byName, "MOONCAKE_PROTOCOL")
	require.Contains(t, byName, "MOONCAKE_GLOBAL_SEGMENT_SIZE")
	require.Contains(t, byName, "MOONCAKE_DEVICE")

	assert.Equal(
		t,
		"status.podIP",
		byName["MOONCAKE_LOCAL_HOSTNAME"].ValueFrom.FieldRef.FieldPath,
	)
	assert.Equal(
		t,
		"mooncake-master.mooncake-system.svc:50051",
		byName["MOONCAKE_MASTER"].Value,
	)
	assert.Equal(
		t,
		"http://mooncake-master.mooncake-system.svc:8080/metadata",
		byName["MOONCAKE_TE_META_DATA_SERVER"].Value,
	)
	assert.Equal(t, "rdma", byName["MOONCAKE_PROTOCOL"].Value)
	assert.Equal(t, "0", byName["MOONCAKE_GLOBAL_SEGMENT_SIZE"].Value)
	assert.Equal(t, "mlx5_0", byName["MOONCAKE_DEVICE"].Value)
}

func TestExternalMooncakeEngineEnvironmentWithoutDevice(t *testing.T) {
	r := testReconciler()
	cfg := validExternalMooncakeConfig()
	cfg.DeviceName = ""
	r.mooncake = cfg

	env := r.mooncakeEngineEnv()
	for _, item := range env {
		assert.NotEqual(t, "MOONCAKE_DEVICE", item.Name)
	}
}

func TestExternalMooncakeMergeEnvironment(t *testing.T) {
	existing := []corev1.EnvVar{
		{Name: "MODEL_NAME", Value: "test-model"},
		{Name: "MOONCAKE_PROTOCOL", Value: "tcp"},
	}

	additions := []corev1.EnvVar{
		{Name: "MOONCAKE_PROTOCOL", Value: "rdma"},
		{Name: "MOONCAKE_MASTER", Value: "mooncake-master:50051"},
	}

	result := mergeEnvVars(existing, additions)

	byName := make(map[string]corev1.EnvVar, len(result))
	for _, item := range result {
		byName[item.Name] = item
	}

	assert.Len(t, result, 3)
	assert.Equal(t, "test-model", byName["MODEL_NAME"].Value)
	assert.Equal(t, "rdma", byName["MOONCAKE_PROTOCOL"].Value)
	assert.Equal(t, "mooncake-master:50051", byName["MOONCAKE_MASTER"].Value)
}

func TestExternalMooncakePrefillHiCacheConfiguration(t *testing.T) {
	r := testReconciler()
	r.mooncake = validExternalMooncakeConfig()

	evt := sglangPDEvent()

	configured, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRolePrefill},
	)
	require.NoError(t, err)

	args, ok := configured.argsForRole(serveRolePrefill)
	require.NotNil(t, args)
	require.NotNil(t, ok)

	assert.Equal(t, "mooncake", args["hicache-storage-backend"])

	var extra map[string]any
	require.NoError(
		t,
		json.Unmarshal(
			[]byte(args["hicache-storage-backend-extra-config"]),
			&extra,
		),
	)

	assert.Equal(
		t,
		"mooncake-master.mooncake-system.svc:50051",
		extra["master_server_address"],
	)
	assert.Equal(
		t,
		"http://mooncake-master.mooncake-system.svc:8080/metadata",
		extra["metadata_server"],
	)
	assert.Equal(t, "0", extra["global_segment_size"])
	assert.Equal(t, "rdma", extra["protocol"])
	assert.Equal(t, "mlx5_0", extra["device_name"])
}

func TestExternalMooncakeDecodeHiCacheDisabledByDefault(t *testing.T) {
	r := testReconciler()
	r.mooncake = validExternalMooncakeConfig()

	evt := sglangPDEvent()

	configured, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRoleDecode},
	)
	require.NoError(t, err)

	args, ok := configured.argsForRole(serveRoleDecode)
	require.NotNil(t, args)
	require.NotNil(t, ok)

	assert.Empty(t, args["hicache-storage-backend"])
	assert.Empty(t, args["disaggregation-decode-enable-offload-kvcache"])
}

func TestExternalMooncakeDecodeHiCacheOptIn(t *testing.T) {
	r := testReconciler()
	cfg := validExternalMooncakeConfig()
	cfg.EnableDecodeHiCache = true
	r.mooncake = cfg

	evt := sglangPDEvent()

	configured, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRoleDecode},
	)
	require.NoError(t, err)

	args, ok := configured.argsForRole(serveRoleDecode)
	require.NotNil(t, args)
	require.NotNil(t, ok)

	assert.Equal(t, "mooncake", args["hicache-storage-backend"])
	assert.Equal(
		t,
		"flag:true",
		args["disaggregation-decode-enable-offload-kvcache"],
	)
}

func TestExternalMooncakeRejectsConflictingBackend(t *testing.T) {
	r := testReconciler()
	r.mooncake = validExternalMooncakeConfig()

	evt := sglangPDEvent()
	evt.RoleEngineArgs[0].EngineArgs["hicache-storage-backend"] = "hf3fs"

	_, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRolePrefill},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicts")
}

func TestExternalMooncakeRejectsConflictingExtraConfig(t *testing.T) {
	r := testReconciler()
	r.mooncake = validExternalMooncakeConfig()

	evt := sglangPDEvent()
	evt.RoleEngineArgs[0].EngineArgs["hicache-storage-backend-extra-config"] =
		`{"protocol":"tcp"}`

	_, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRolePrefill},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicts")
}

func TestExternalMooncakeDisabledDoesNotInjectConfiguration(t *testing.T) {
	r := testReconciler()
	cfg := validExternalMooncakeConfig()
	cfg.Enabled = false
	r.mooncake = cfg

	evt := sglangPDEvent()

	configured, err := r.configureSGLangMooncakeEvent(
		evt,
		serveRole{Name: serveRolePrefill},
	)
	require.NoError(t, err)

	args, ok := configured.argsForRole(serveRolePrefill)
	require.NotNil(t, args)
	require.NotNil(t, ok)

	assert.Empty(t, args["hicache-storage-backend"])
	assert.Empty(t, args["hicache-storage-backend-extra-config"])
}
