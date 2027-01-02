//go:build !windows

package main

import "github.com/marcfargas/go-mapi/internal/mapi/policy"

func readUpdatePolicy() policy.Policy { return policy.Defaults() }

func publicUpdateState(raw UpdateState) UpdateState { return applyUpdateChecksPolicy(raw) }
