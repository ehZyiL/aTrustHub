//go:build !windows

package service

func writeRecoverySeal(string) error { return nil }

func TrustedRecovery(string) bool { return false }
