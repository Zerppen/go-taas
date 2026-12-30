package controller

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// SGLangMooncakeConfig describes an externally managed Mooncake dependency.
// Go-TaaS consumes the existing Mooncake service; it does not provision it.
type SGLangMooncakeConfig struct {
	Enabled             bool
	MasterServerAddress string
	MetadataServer      string
	Protocol            string
	DeviceName          string
	EnableDecodeHiCache bool
}

func (c SGLangMooncakeConfig) normalized() SGLangMooncakeConfig {
	c.MasterServerAddress = strings.TrimSpace(c.MasterServerAddress)
	c.MetadataServer = strings.TrimSpace(c.MetadataServer)
	c.Protocol = strings.ToLower(strings.TrimSpace(c.Protocol))
	c.DeviceName = strings.TrimSpace(c.DeviceName)

	if c.Protocol == "" {
		c.Protocol = "rdma"
	}

	return c
}

func (c SGLangMooncakeConfig) validate() error {
	if !c.Enabled {
		return nil
	}

	c = c.normalized()

	if c.MasterServerAddress == "" {
		return fmt.Errorf("controller: Mooncake masterServerAddress is required")
	}

	if _, _, err := net.SplitHostPort(c.MasterServerAddress); err != nil {
		return fmt.Errorf(
			"controller: invalid Mooncake masterServerAddress %q: %w",
			c.MasterServerAddress,
			err,
		)
	}

	if c.MetadataServer == "" {
		return fmt.Errorf("controller: Mooncake metadataServer is required")
	}

	metadataURL, err := url.Parse(c.MetadataServer)
	if err != nil || metadataURL.Host == "" ||
		(metadataURL.Scheme != "http" && metadataURL.Scheme != "https") {
		return fmt.Errorf(
			"controller: invalid Mooncake metadataServer URL %q",
			c.MetadataServer,
		)
	}

	if c.Protocol != "rdma" && c.Protocol != "tcp" {
		return fmt.Errorf(
			"controller: Mooncake protocol must be rdma or tcp, got %q",
			c.Protocol,
		)
	}

	if c.Protocol == "tcp" && c.DeviceName != "" {
		return fmt.Errorf(
			"controller: Mooncake deviceName is only valid when protocol=rdma",
		)
	}

	return nil
}

func (r *k8sReconciler) configureSGLangMooncakeEvent(
	evt changeEvent,
	role serveRole,
) (changeEvent, error) {
	cfg := r.mooncake.normalized()

	if !cfg.Enabled || !isSGLangNativePD(evt) {
		return evt, nil
	}

	args, _ := evt.argsForRole(role.Name)

	// Decode HiCache remains opt-in. An explicitly configured Mooncake
	// backend is still allowed when Decode HiCache is not enabled by default.
	if role.Name == serveRoleDecode &&
		!cfg.EnableDecodeHiCache &&
		strings.TrimSpace(args["hicache-storage-backend"]) == "" {
		return evt, nil
	}

	if backend := strings.TrimSpace(args["hicache-storage-backend"]); backend != "" && backend != "mooncake" {
		return evt, fmt.Errorf(
			"controller: external Mooncake configuration conflicts with %s hicache-storage-backend=%q",
			role.Name,
			backend,
		)
	}

	extra := map[string]any{
		"master_server_address": cfg.MasterServerAddress,
		"metadata_server":       cfg.MetadataServer,
		"global_segment_size":   "0",
		"protocol":              cfg.Protocol,
	}

	if cfg.DeviceName != "" {
		extra["device_name"] = cfg.DeviceName
	}

	if raw := strings.TrimSpace(args["hicache-storage-backend-extra-config"]); raw != "" {
		var existing map[string]any
		if err := json.Unmarshal([]byte(raw), &existing); err != nil {
			return evt, fmt.Errorf(
				"controller: invalid Mooncake HiCache extra config: %w",
				err,
			)
		}

		if existing == nil {
			existing = make(map[string]any)
		}

		for key, value := range extra {
			if current, ok := existing[key]; ok &&
				fmt.Sprint(current) != fmt.Sprint(value) {
				return evt, fmt.Errorf(
					"controller: Mooncake HiCache extra config %s=%v conflicts with external configuration value %v",
					key,
					current,
					value,
				)
			}
			existing[key] = value
		}

		extra = existing
	}

	encoded, err := json.Marshal(extra)
	if err != nil {
		return evt, fmt.Errorf("controller: encode Mooncake HiCache config: %w", err)
	}

	roleValues := map[string]string{
		"hicache-storage-backend":              "mooncake",
		"hicache-storage-backend-extra-config": string(encoded),
	}

	if role.Name == serveRoleDecode {
		roleValues["disaggregation-decode-enable-offload-kvcache"] = "flag:true"
	}

	return mergeRoleEngineArgs(evt, role.Name, roleValues), nil
}

func mergeRoleEngineArgs(
	evt changeEvent,
	role string,
	values map[string]string,
) changeEvent {
	for i := range evt.RoleEngineArgs {
		if evt.RoleEngineArgs[i].Role != role {
			continue
		}

		if evt.RoleEngineArgs[i].EngineArgs == nil {
			evt.RoleEngineArgs[i].EngineArgs = make(map[string]string)
		}

		for key, value := range values {
			evt.RoleEngineArgs[i].EngineArgs[key] = value
		}

		return evt
	}

	evt.RoleEngineArgs = append(evt.RoleEngineArgs, roleEngineArgs{
		Role:       role,
		EngineArgs: values,
	})

	return evt
}

func (r *k8sReconciler) mooncakeEngineEnv() []corev1.EnvVar {
	cfg := r.mooncake.normalized()

	vars := []corev1.EnvVar{
		{
			Name: "MOONCAKE_LOCAL_HOSTNAME",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "status.podIP",
				},
			},
		},
		{
			Name:  "MOONCAKE_MASTER",
			Value: cfg.MasterServerAddress,
		},
		{
			Name:  "MOONCAKE_TE_META_DATA_SERVER",
			Value: cfg.MetadataServer,
		},
		{
			Name:  "MOONCAKE_PROTOCOL",
			Value: cfg.Protocol,
		},
		{
			Name:  "MOONCAKE_GLOBAL_SEGMENT_SIZE",
			Value: "0",
		},
	}

	if cfg.DeviceName != "" {
		vars = append(vars, corev1.EnvVar{
			Name:  "MOONCAKE_DEVICE",
			Value: cfg.DeviceName,
		})
	}

	return vars
}

func mergeEnvVars(existing, additions []corev1.EnvVar) []corev1.EnvVar {
	byName := make(map[string]corev1.EnvVar, len(existing)+len(additions))

	for _, item := range existing {
		byName[item.Name] = item
	}

	for _, item := range additions {
		byName[item.Name] = item
	}

	out := make([]corev1.EnvVar, 0, len(byName))
	for _, item := range byName {
		out = append(out, item)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})

	return out
}

func (r *k8sReconciler) validateMooncakeForSGLang(evt changeEvent) error {
	if !r.mooncake.Enabled || !isSGLangNativePD(evt) {
		return nil
	}

	if err := r.mooncake.validate(); err != nil {
		return err
	}

	for _, role := range []string{serveRolePrefill, serveRoleDecode} {
		args, _ := evt.argsForRole(role)

		if backend := strings.TrimSpace(args["hicache-storage-backend"]); backend != "" && backend != "mooncake" {
			return fmt.Errorf(
				"controller: external Mooncake configuration conflicts with %s HiCache backend %q",
				role,
				backend,
			)
		}

		if _, err := r.configureSGLangMooncakeEvent(
			evt,
			serveRole{Name: role},
		); err != nil {
			return err
		}
	}

	return nil
}
