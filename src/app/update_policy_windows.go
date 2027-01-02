//go:build windows

package main

import (
	"errors"
	"os"
	"sync"

	"github.com/marcfargas/go-mapi/internal/mapi/policy"
)

// Earlier updates can leave the shared directory admin-only. Avoid
// logging that same denial on every tray refresh.
var logPolicyAccessDenied sync.Once

func readUpdatePolicy() policy.Policy {
	s, err := readMachinePolicy()
	if errors.Is(err, os.ErrPermission) {
		logPolicyAccessDenied.Do(func() { logInfo("updates: machine policy: %v", err) })
	} else if err != nil {
		logInfo("updates: machine policy: %v", err)
	}
	if err = s.ReadUser(); err != nil {
		logInfo("updates: user policy: %v", err)
	}
	return resolveUpdatePolicy(s)
}

func publicUpdateState(raw UpdateState) UpdateState {
	channel := updateDistributionChannel()
	return applyUpdateChecksPolicy(effectiveUpdateState(raw, channel, readPublicMachineStatus()))
}
