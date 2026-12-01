package desktop

import (
	"os"
	"runtime"
	"testing"
)

func TestDesktopRuntimeDefaultsToLocalVFS(t *testing.T) {
	t.Setenv("GIO_USE_VFS", "")
	if err := os.Unsetenv("GIO_USE_VFS"); err != nil {
		t.Fatal(err)
	}
	restore := prepareDesktopEnvironment()
	t.Cleanup(restore)
	got, set := os.LookupEnv("GIO_USE_VFS")
	if runtime.GOOS == "linux" {
		if !set || got != "local" {
			t.Fatalf("Linux icon loading must use local VFS without GVFS RPCs: got %q, set=%v", got, set)
		}
	} else if set {
		t.Fatalf("non-Linux runtime changed GIO_USE_VFS to %q", got)
	}
	restore()
	restore()
	if got, set := os.LookupEnv("GIO_USE_VFS"); set {
		t.Fatalf("default leaked beyond desktop initialization: %q", got)
	}
}

func TestDesktopRuntimePreservesExplicitVFS(t *testing.T) {
	for _, value := range []string{"local", "gvfs", ""} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("GIO_USE_VFS", value)
			restore := prepareDesktopEnvironment()
			t.Cleanup(restore)
			restore()
			if got := os.Getenv("GIO_USE_VFS"); got != value {
				t.Fatalf("explicit VFS preference changed: got %q, want %q", got, value)
			}
		})
	}
}
