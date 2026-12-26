//go:build !windows || bindings

package main

func detachWorkingDirPlatform(func(string) error) error { return nil }
