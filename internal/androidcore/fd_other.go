//go:build !linux && !android

package androidcore

import (
	"context"
	"errors"
	"os"
)

func receiveTUN(context.Context, FDRequest) (*os.File, error) {
	return nil, errors.New("Android TUN descriptor transfer requires Android or Linux")
}
