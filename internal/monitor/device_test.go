package monitor

import "github.com/kpfaulkner/tapo/internal/plug"

// The real client must stay usable wherever a simulated plug is.
var _ Device = (*plug.Client)(nil)
