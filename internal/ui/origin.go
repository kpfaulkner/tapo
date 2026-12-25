package ui

import (
	"fmt"
	"strings"
)

// originText says how much of some use was not recorded as it happened, or is empty
// if that is too little to see. The amounts are in kWh.
func originText(caughtUp, estimated float64) string {
	var parts []string
	if caughtUp >= 0.0005 {
		parts = append(parts, fmt.Sprintf("%.3f from the plug's history", caughtUp))
	}
	if estimated >= 0.0005 {
		parts = append(parts, fmt.Sprintf("%.3f estimated", estimated))
	}
	if len(parts) == 0 {
		return ""
	}
	return ", of which " + strings.Join(parts, " and ")
}

// originNote says the same about the costs of a period, in sentences.
func originNote(caughtUp, estimated float64) string {
	var parts []string
	if caughtUp >= 0.005 {
		parts = append(parts, fmt.Sprintf("%.2f kWh came from the plugs' own history, which is by the hour.", caughtUp))
	}
	if estimated >= 0.005 {
		parts = append(parts, fmt.Sprintf("%.2f kWh was used while nothing was recording, and is spread evenly over that time.", estimated))
	}
	return strings.Join(parts, " ")
}
