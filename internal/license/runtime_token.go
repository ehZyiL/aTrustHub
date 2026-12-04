package license

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/mythologyli/zju-connect/hublicense"
)

var ErrDesktopLicense = hublicense.ErrLicense

type DesktopLeaseClaims = hublicense.Claims

func (client *OAuthClient) VerifyDesktopLease(token string, trust *hublicense.Trust, subject string, lease DesktopLeaseRequest, now time.Time) (DesktopLeaseClaims, error) {
	claims, err := trust.Verify(token, now)
	if err != nil || claims.Issuer != client.issuer || claims.Subject != subject || claims.DeviceID != lease.DeviceID || claims.RunID != lease.RunID {
		return DesktopLeaseClaims{}, ErrDesktopLicense
	}
	_, deviceJKT, deviceErr := desktopDeviceKey(lease.DeviceKey)
	_, runJKT, runErr := desktopDeviceKey(lease.RunKey)
	if deviceErr != nil || runErr != nil || deviceJKT == runJKT || claims.DeviceJKT != deviceJKT || claims.Confirmation.JKT != runJKT {
		return DesktopLeaseClaims{}, ErrDesktopLicense
	}
	return claims, nil
}

func uniqueJSONObject(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for decoder.More() {
		field, err := decoder.Token()
		name, valid := field.(string)
		folded := strings.ToLower(name)
		if err != nil || !valid || seen[folded] {
			return false
		}
		seen[folded] = true
		var value json.RawMessage
		if decoder.Decode(&value) != nil || (folded == "cnf" && !uniqueJSONObject(value)) {
			return false
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return err == io.EOF
}
