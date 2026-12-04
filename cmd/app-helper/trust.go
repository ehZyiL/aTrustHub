//go:build linux || windows

package main

import (
	"fmt"

	"github.com/mythologyli/zju-connect/hublicense"
)

// embeddedTrust parses the build-time product licence trust. Release packages
// must carry it; development builds stay without trust and therefore serve the
// old unlicensed protocol.
func embeddedTrust() (*hublicense.Trust, error) {
	if desktopLicenseBuild == "" {
		return nil, nil
	}
	return hublicense.ParseEmbeddedTrust(desktopLicenseBuild)
}

// authorizationState reports what the packaging probe should print: yes when
// this binary verifies desktop licences, no when it was built without embedded
// trust. A broken payload is an error, so a release package cannot pass by
// shipping an unreadable configuration.
func authorizationState() (string, error) {
	trust, err := embeddedTrust()
	if err != nil {
		return "", err
	}
	if trust == nil {
		return "no", nil
	}
	return "yes", nil
}

func reportAuthorizationRequired() error {
	state, err := authorizationState()
	if err != nil {
		return err
	}
	fmt.Println(state)
	return nil
}
