package appcore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
)

var ErrPairingRequired = errors.New("portable relay profile requires pairing on this device")

// ConnectionProfile is an explicit allow-list, not a serialization of a runtime
// AccessPoint. A certificate hint is untrusted until confirmed on this device.
type ConnectionProfile struct {
	ID              string        `json:"id"`
	Stamp           library.Stamp `json:"stamp"`
	Name            string        `json:"name"`
	Protocol        string        `json:"protocol"`
	Server          string        `json:"server"`
	Port            int           `json:"port"`
	Username        string        `json:"username,omitempty"`
	AuthMode        string        `json:"authMode,omitempty"`
	LoginDomain     string        `json:"loginDomain,omitempty"`
	RemoteDNS       string        `json:"remoteDNS,omitempty"`
	InternalDomains []string      `json:"internalDomains,omitempty"`
	HealthTarget    string        `json:"healthTarget,omitempty"`
	CertificateHint string        `json:"certificateHint,omitempty"`
	PairingRequired bool          `json:"pairingRequired,omitempty"`
}

func projectPoint(point model.AccessPoint) ConnectionProfile {
	return ConnectionProfile{Name: point.Name, Protocol: point.Protocol, Server: point.Server, Port: point.Port,
		Username: point.Username, AuthMode: point.AuthMode, LoginDomain: point.LoginDomain,
		RemoteDNS: point.RemoteDNS, InternalDomains: slices.Clone(point.InternalDomains), HealthTarget: point.HealthTarget,
		CertificateHint: point.CertificateSHA256, PairingRequired: point.IsRelay()}
}

func profileHash(p ConnectionProfile) string {
	p.ID, p.Stamp = "", library.Stamp{}
	data, _ := json.Marshal(p)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// ProfileDraft produces an unconnected local candidate. The caller must apply
// the target platform's complete config validator, choose local network policy,
// obtain credentials and confirm certificate trust independently.
func ProfileDraft(p ConnectionProfile, localID string) (model.AccessPoint, error) {
	if !library.ValidID(p.ID) || !library.ValidID(localID) || p.Stamp.Counter == 0 || p.Stamp.Counter >= library.MaxCounter || !library.ValidID(p.Stamp.ActorID) {
		return model.AccessPoint{}, library.ErrInvalid
	}
	if p.PairingRequired || p.Protocol == model.ProtocolLANRelay {
		return model.AccessPoint{}, ErrPairingRequired
	}
	if p.Protocol != model.ProtocolATrust && p.Protocol != model.ProtocolEasyConnect {
		return model.AccessPoint{}, library.ErrInvalid
	}
	point := model.AccessPoint{ID: localID, Name: p.Name, Protocol: p.Protocol, Server: p.Server, Port: p.Port,
		Username: p.Username, AuthMode: p.AuthMode, LoginDomain: p.LoginDomain, RemoteDNS: p.RemoteDNS,
		InternalDomains: slices.Clone(p.InternalDomains), HealthTarget: p.HealthTarget}
	// Validate portable fields using a disposable routing flag. The returned
	// candidate has no local listener, capture setting or auto-connect intent.
	validation := point
	validation.InPool = true
	validation.CertificateSHA256 = p.CertificateHint
	if err := validation.Validate(); err != nil {
		return model.AccessPoint{}, library.ErrInvalid
	}
	return point, nil
}

type PortableLibrary struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Shared        library.Shared      `json:"shared"`
	Profiles      []ConnectionProfile `json:"profiles"`
}

func reconcileProfiles(d *library.Document, cfg model.Config) error {
	for _, point := range cfg.Points {
		if err := d.SetProfileHash(point.ID, profileHash(projectPoint(point))); err != nil {
			return err
		}
	}
	d.PruneLocalBindings(cfg)
	return nil
}

// portableSnapshot rejects stale hashes rather than pairing new metadata with
// an older stamp after a config commit whose library write failed.
func portableSnapshot(cfg model.Config, d library.Document) (PortableLibrary, error) {
	out := PortableLibrary{SchemaVersion: library.SchemaVersion, Shared: d.Clone().Shared, Profiles: []ConnectionProfile{}}
	for _, point := range cfg.Points {
		p := projectPoint(point)
		found := false
		for _, b := range d.Local.PointBindings {
			if b.LocalPointID != point.ID {
				continue
			}
			if b.ProfileHash != profileHash(p) || b.ProfileStamp == nil {
				return PortableLibrary{}, library.ErrConflict
			}
			p.ID, p.Stamp = b.PointRef, *b.ProfileStamp
			found = true
			break
		}
		if !found {
			return PortableLibrary{}, library.ErrConflict
		}
		out.Profiles = append(out.Profiles, p)
	}
	return out, nil
}
