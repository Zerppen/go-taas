package accelerator

import "strings"

// RequiresPartitionMode reports whether an inference service on this
// accelerator/card combination must run on a partitioned device (a vGPU or
// DRS slice) instead of a whole card.
//
// Enflame S60 is deployed through GCushare DRS: the node advertises
// enflame.com/drs-gcu slices and the GCushare device plugin expects HAMi's
// allocation annotations. A whole-card Enflame service would request no
// usable device and must be rejected rather than silently scheduled.
func RequiresPartitionMode(accelerator, cardType string) bool {
	accelerator = strings.ToLower(strings.TrimSpace(accelerator))
	cardType = strings.ToUpper(strings.TrimSpace(cardType))
	return accelerator == "enflame" || cardType == "S60"
}
