package main

import (
	"fmt"
	"os"

	"github.com/ehzyil/connect-hub/internal/relay/process"
	"github.com/mythologyli/zju-connect/hublicense"
)

var desktopLicenseBuild string

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--protocol-version" {
		_, _ = fmt.Fprintln(os.Stdout, process.ProtocolVersionString())
		return
	}
	var trust *hublicense.Trust
	if desktopLicenseBuild != "" {
		var err error
		trust, err = hublicense.ParseEmbeddedTrust(desktopLicenseBuild)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "--authorization-required" {
		if trust == nil {
			_, _ = fmt.Fprintln(os.Stdout, "no")
			return
		}
		_, _ = fmt.Fprintln(os.Stdout, "yes")
		return
	}
	if err := process.ChildMainWithTrust(os.Stdin, os.Stdout, trust); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
