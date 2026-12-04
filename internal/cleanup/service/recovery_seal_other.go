//go:build !windows

package service

import (
	"context"
	"errors"
)

func RestoreTrustedBackup(context.Context, string, *ReportWriter) error {
	return errors.New("trusted cleanup recovery is only supported on Windows")
}
