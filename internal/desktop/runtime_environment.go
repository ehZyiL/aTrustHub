package desktop

import (
	"os"
	"runtime"
	"sync"
)

// GTK's image loader uses GIO even for local icons. GVFS metadata RPCs can
// block that loader before the first window appears; this app only needs
// local files. GIO caches the backend; restore the environment after startup
// so external applications do not inherit our default. Keep explicit overrides.
func prepareDesktopEnvironment() func() {
	if runtime.GOOS == "linux" {
		if _, set := os.LookupEnv("GIO_USE_VFS"); !set {
			_ = os.Setenv("GIO_USE_VFS", "local")
			return sync.OnceFunc(func() { _ = os.Unsetenv("GIO_USE_VFS") })
		}
	}
	return func() {}
}
