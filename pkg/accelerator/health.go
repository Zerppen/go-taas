package accelerator

// ComputeHealth derives the composite accelerator health from the three raw
// node signals (accelerator inventory AD2). It is shared by the accelerator
// and vGPU projections so a node does not read healthy on one page and
// unknown on the other.
func ComputeHealth(vendor, readiness, devicePluginState string) string {
	if vendor == "unspecified" {
		switch readiness {
		case "ready":
			return "healthy"
		case "not_ready":
			return "degraded"
		default:
			return "unknown"
		}
	}
	if readiness == "unknown" || devicePluginState == "unknown" {
		return "unknown"
	}
	if readiness == "ready" && devicePluginState == "healthy" {
		return "healthy"
	}
	return "degraded"
}
