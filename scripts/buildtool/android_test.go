package main

import "testing"

// The Android host core reuses the in-process share implementation, so the
// audit must admit exactly those relay packages and keep the desktop runtime out.
func TestAndroidShareBoundaryIsNarrow(t *testing.T) {
	const hub = "github.com/ehzyil/connect-hub/internal/"
	allowed := []string{
		hub + "relay",
		hub + "relay/adapter",
		hub + "relay/client",
		hub + "relay/contract",
		hub + "relay/ctxlock",
		hub + "relay/discovery",
		hub + "relay/discovery/contract",
	}
	for _, path := range allowed {
		if forbiddenAndroidDependency(androidHostCore, path) {
			t.Fatalf("host core must be allowed to link %s", path)
		}
	}
	rejected := []string{
		// A subpackage that is not listed explicitly is refused: the allow list
		// is per package, never a parent prefix.
		hub + "relay/unreviewed",
		hub + "relay/discovery/unreviewed",
		hub + "relay/process",
		hub + "relay/firewall",
		hub + "relay/firewall/wfp",
		hub + "desktop",
		hub + "capture",
		hub + "wincapture",
		hub + "localapps",
		hub + "cleanup",
		"github.com/egoist/mygo",
		"github.com/mythologyli/zju-connect/stack/tun",
	}
	for _, path := range rejected {
		if !forbiddenAndroidDependency(androidHostCore, path) {
			t.Fatalf("host core must not link %s", path)
		}
	}
}

// A positive case for one entry point must not widen the others: the probe and
// the worker only ever link the contracts.
func TestAndroidShareBoundaryIsEntrySpecific(t *testing.T) {
	for _, pkg := range []string{"./cmd/android-probe", "./cmd/connect-hub-worker"} {
		for _, path := range []string{
			"github.com/ehzyil/connect-hub/internal/relay",
			"github.com/ehzyil/connect-hub/internal/relay/adapter",
			"github.com/ehzyil/connect-hub/internal/relay/discovery",
			"github.com/ehzyil/connect-hub/internal/desktop",
		} {
			if !forbiddenAndroidDependency(pkg, path) {
				t.Fatalf("%s must not link %s", pkg, path)
			}
		}
		if forbiddenAndroidDependency(pkg, "github.com/ehzyil/connect-hub/internal/relay/contract") {
			t.Fatalf("%s must keep the relay contract", pkg)
		}
	}
}

// A prefix match must not admit a look-alike package.
func TestAndroidShareBoundaryRejectsLookAlikes(t *testing.T) {
	const hub = "github.com/ehzyil/connect-hub/internal/"
	for _, path := range []string{
		hub + "relay/process/xxx",
		hub + "relay/firewall/xxx",
		hub + "relay/process/child",
		hub + "desktop/anything",
	} {
		if !forbiddenAndroidDependency(androidHostCore, path) {
			t.Fatalf("look-alike dependency %s must be rejected", path)
		}
	}
}
