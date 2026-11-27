// app-core is the Android-owned application process; no window or system
// network changes are made here. Host IPC owns credentials and TUN resources.
package main

import (
	"context"
	"flag"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/ehzyil/connect-hub/internal/androidcore"
)

func main() {
	input, output := os.Stdin, os.Stdout
	// Upstream diagnostics can contain authentication material. Direct stdout,
	// stderr and the standard logger are discarded; IPC uses the saved handle.
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		os.Exit(1)
	}
	os.Stdout, os.Stderr = null, null
	log.SetOutput(io.Discard)
	var options androidcore.ControlOptions
	var dns string
	flags := flag.NewFlagSet("app-core", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&options.Directory, "data-dir", "", "private application config directory")
	flags.StringVar(&options.RunID, "run-id", "", "host run identity")
	flags.StringVar(&options.Worker.Path, "worker", "", "absolute packaged Worker executable")
	flags.StringVar(&options.WorkerSHA256, "worker-sha256", "", "packaged Worker receipt digest")
	flags.BoolVar(&options.Network.UIDExcluded, "uid-excluded", false, "host-confirmed UID bypass")
	flags.Uint64Var(&options.Network.Epoch, "network-epoch", 0, "physical network policy epoch")
	flags.StringVar(&dns, "physical-dns", "", "comma-separated IPv4 DNS addresses")
	if flags.Parse(os.Args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(options.Directory) {
		os.Exit(2)
	}
	options.Network.DNSServers = strings.Split(dns, ",")
	options.Worker.UIDExcluded, options.Worker.NetworkEpoch, options.Worker.DNSServers = options.Network.UIDExcluded, options.Network.Epoch, options.Network.DNSServers
	if err := androidcore.RunControl(context.Background(), input, output, options); err != nil {
		os.Exit(1)
	}
}
