package androidcore

import (
	"context"
	"os"

	"github.com/ehzyil/connect-hub/internal/androidfd"
)

// FDRequest and its helpers are re-exported so the core code keeps one name.
// The descriptor transfer itself lives in the leaf package androidfd, which the
// platform probe also uses without the share runtime.
type FDRequest = androidfd.FDRequest

// ReceiveTUN duplicates a descriptor owned by the service.
func ReceiveTUN(ctx context.Context, request FDRequest) (*os.File, error) {
	return androidfd.ReceiveTUN(ctx, request)
}

// ProbeTUN checks deadline support and that Close wakes a blocked reader.
func ProbeTUN(file *os.File) error { return androidfd.ProbeTUN(file) }
