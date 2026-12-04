//go:build !windows

package taskio

import "os"

func privateDir(dir string) error { return os.Mkdir(dir, 0700) }

func ProtectCurrentUser([]byte) ([]byte, error) { return nil, os.ErrPermission }

func UnprotectCurrentUser([]byte) ([]byte, error) { return nil, os.ErrPermission }

func CurrentUserSID() (string, error) { return "", os.ErrPermission }

func sharingViolation(error) bool { return false }
