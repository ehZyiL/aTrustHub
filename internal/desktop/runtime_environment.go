package desktop

import (
	"os"
	"runtime"
)

// GTK's image loader uses GIO even for local icons. GVFS metadata RPCs can
// block that loader before the first window appears; this app only needs
// local files. Keep an explicit environment override for desktop integration.
func prepareDesktopEnvironment() {
	if runtime.GOOS == "linux" {
		if _, set := os.LookupEnv("GIO_USE_VFS"); !set {
			_ = os.Setenv("GIO_USE_VFS", "local")
		}
	}
}
