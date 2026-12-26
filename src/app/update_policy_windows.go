//go:build windows

package main

func publicUpdateState(raw UpdateState) UpdateState {
	channel := updateDistributionChannel()
	return applyUpdateChecksPolicy(effectiveUpdateState(raw, channel, readPublicMachineStatus()))
}
