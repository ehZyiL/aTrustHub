package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ehzyil/connect-hub/internal/capture"
	"github.com/mythologyli/zju-connect/hublicense"
)

var desktopLicenseBuild string

func run() error {
	uid := flag.Int("uid", -1, "authorized desktop user UID")
	recoverOnly := flag.Bool("recover", false, "recover owned resources and exit")
	protocolVersion := flag.Bool("protocol-version", false, "print the capture helper protocol version")
	authorizationRequired := flag.Bool("authorization-required", false, "report whether desktop licence trust is embedded")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected helper arguments")
	}
	if *protocolVersion {
		fmt.Println(capture.ProtocolVersion)
		return nil
	}
	if *authorizationRequired {
		if *uid != -1 || *recoverOnly {
			return fmt.Errorf("unexpected helper arguments")
		}
		return reportAuthorizationRequired()
	}
	var trust *hublicense.Trust
	if !*recoverOnly {
		var err error
		trust, err = embeddedTrust()
		if err != nil {
			return err
		}
	}
	s, err := capture.NewLicensedService(*uid, trust)
	if err != nil {
		return err
	}
	if *recoverOnly {
		defer s.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return s.DrainAliases(ctx)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	err = s.Serve(ctx)
	closeErr := s.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
