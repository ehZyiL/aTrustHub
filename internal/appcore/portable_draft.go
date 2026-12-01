package appcore

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
)

// ProfileChoice is an explicit local decision. Names/addresses are never used
// to join independently created points. No listener or auto-connect is copied.
// UseExisting reuses only the same portable identity or an unbound local point;
// reconciling two existing identities and their references is a separate action.
type ProfileChoice struct {
	PointRef     string
	LocalPointID string
	UseExisting  bool
	InPool       bool
}

type PortableIssue struct{ PointRef, Code string }

// PortableDraft is an offline review artifact, not a second runtime store.
// Pending retains untrusted certificate hints and unpaired relay descriptions
// for lossless conversion; neither is assigned to an active access point.
// A future import UI must review these before committing anything to a host.
type PortableDraft struct {
	Config  model.Config
	Library library.Document
	Pending []ConnectionProfile
	Issues  []PortableIssue
}

func DecodePortable(data []byte) (PortableLibrary, error) {
	var p PortableLibrary
	if err := library.DecodeValue(data, &p); err != nil {
		return p, err
	}
	if err := p.Validate(); err != nil {
		return PortableLibrary{}, err
	}
	return p, nil
}

func portableText(s string, limit int) bool {
	return utf8.ValidString(s) && len(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (p PortableLibrary) Validate() error {
	if p.SchemaVersion != library.SchemaVersion {
		return library.ErrVersion
	}
	if err := p.Shared.Validate(); err != nil {
		return err
	}
	encoded, err := json.Marshal(p)
	if err != nil || len(encoded) > library.MaxBytes {
		return library.ErrLimit
	}
	seen := map[string]bool{}
	for _, profile := range p.Profiles {
		if seen[profile.ID] || !library.ValidID(profile.ID) || profile.Stamp.Counter == 0 || profile.Stamp.Counter >= library.MaxCounter || !library.ValidID(profile.Stamp.ActorID) {
			return library.ErrInvalid
		}
		seen[profile.ID] = true
		if !portableText(profile.Name, 1024) || !portableText(profile.Server, 253) || !portableText(profile.Username, 1024) || !portableText(profile.LoginDomain, 1024) || !portableText(profile.HealthTarget, 1024) || len(profile.InternalDomains) > 1024 {
			return library.ErrInvalid
		}
		if profile.PairingRequired != (profile.Protocol == model.ProtocolLANRelay) {
			return library.ErrInvalid
		}
		if profile.PairingRequired {
			// No relay identity, key, token or authorization is in this DTO.
			if profile.Port < 1 || profile.Port > 65535 || profile.Server == "" || strings.ContainsAny(profile.Server, " /?#@\\") {
				return library.ErrInvalid
			}
			continue
		}
		if _, err := ProfileDraft(profile, "validation-only"); err != nil {
			return err
		}
	}
	return nil
}

// PreparePortableImport converts copies only; it never saves files, touches a
// Manager, transfers trust, enables capture, or initiates a connection. Hosts
// supply their actual complete platform validator. Invalid/over-limit targets
// return no draft, rather than silently dropping selected profiles.
func PreparePortableImport(bundle PortableLibrary, cfg model.Config, document library.Document, choices []ProfileChoice, validate func(model.Config) error) (PortableDraft, error) {
	if validate == nil {
		return PortableDraft{}, library.ErrInvalid
	}
	if err := bundle.Validate(); err != nil {
		return PortableDraft{}, err
	}
	if err := document.Validate(); err != nil {
		return PortableDraft{}, err
	}
	// Config has nested platform fields; preserve existing values without aliasing.
	data, err := json.Marshal(cfg)
	if err != nil {
		return PortableDraft{}, err
	}
	var next model.Config
	if err = json.Unmarshal(data, &next); err != nil {
		return PortableDraft{}, err
	}
	d := document.Clone()
	if err = d.MergeShared(bundle.Shared); err != nil {
		return PortableDraft{}, err
	}
	profiles := map[string]ConnectionProfile{}
	for _, p := range bundle.Profiles {
		profiles[p.ID] = p
		d.Local.NextCounter = max(d.Local.NextCounter, p.Stamp.Counter+1)
	}
	selected, localIDs := map[string]bool{}, map[string]bool{}
	for _, c := range choices {
		p, ok := profiles[c.PointRef]
		if !ok || selected[c.PointRef] || localIDs[c.LocalPointID] || !library.ValidID(c.LocalPointID) {
			return PortableDraft{}, library.ErrInvalid
		}
		selected[c.PointRef], localIDs[c.LocalPointID] = true, true
		candidate, err := ProfileDraft(p, c.LocalPointID)
		if err != nil {
			return PortableDraft{}, err
		}
		if c.UseExisting {
			existing := next.Find(c.LocalPointID)
			if existing == nil {
				return PortableDraft{}, library.ErrNotFound
			}
			if !samePortableFields(projectPoint(*existing), p) {
				return PortableDraft{}, library.ErrConflict
			}
		} else {
			if next.Find(c.LocalPointID) != nil {
				return PortableDraft{}, library.ErrConflict
			}
			candidate.InPool = c.InPool
			next.Points = append(next.Points, candidate)
		}
		if err = d.BindPoint(p.ID, c.LocalPointID); err != nil {
			return PortableDraft{}, err
		}
		if err = d.SetProfileHash(c.LocalPointID, profileHash(projectPoint(*next.Find(c.LocalPointID)))); err != nil {
			return PortableDraft{}, err
		}
	}
	if err = next.Validate(); err != nil {
		return PortableDraft{}, err
	}
	if err = validate(next); err != nil {
		return PortableDraft{}, err
	}
	if err = d.Validate(); err != nil {
		return PortableDraft{}, err
	}
	encoded, _ := json.Marshal(d)
	if len(encoded) > library.MaxBytes {
		return PortableDraft{}, library.ErrLimit
	}
	out := PortableDraft{Config: next, Library: d, Issues: []PortableIssue{}, Pending: make([]ConnectionProfile, 0, len(bundle.Profiles))}
	for _, p := range bundle.Profiles {
		p.InternalDomains = slices.Clone(p.InternalDomains)
		out.Pending = append(out.Pending, p)
		if p.PairingRequired {
			out.Issues = append(out.Issues, PortableIssue{p.ID, "pairing_required"})
		} else if !selected[p.ID] {
			out.Issues = append(out.Issues, PortableIssue{p.ID, "point_unbound"})
		}
		if p.CertificateHint != "" {
			out.Issues = append(out.Issues, PortableIssue{p.ID, "certificate_confirmation_required"})
		}
	}
	return out, nil
}

func samePortableFields(a, b ConnectionProfile) bool {
	a.ID, b.ID = "", ""
	a.Stamp, b.Stamp = library.Stamp{}, library.Stamp{}
	a.CertificateHint, b.CertificateHint = "", ""
	aa, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(aa) == string(bb)
}

// ExportPortableDraft round-trips a reviewed offline artifact, including its
// still-pending hints. Stale metadata fails instead of receiving an old stamp.
// It is intentionally not a production import/persistence or sync endpoint.
func ExportPortableDraft(draft PortableDraft) (PortableLibrary, error) {
	if err := draft.Library.Validate(); err != nil {
		return PortableLibrary{}, err
	}
	out := PortableLibrary{SchemaVersion: library.SchemaVersion, Shared: draft.Library.Clone().Shared, Profiles: []ConnectionProfile{}}
	seen := map[string]bool{}
	for _, p := range draft.Pending {
		if seen[p.ID] {
			return PortableLibrary{}, library.ErrInvalid
		}
		seen[p.ID] = true
		if id := draft.Library.LocalPointID(p.ID); id != "" {
			current := draft.Config.Find(id)
			if current == nil || !samePortableFields(projectPoint(*current), p) {
				return PortableLibrary{}, library.ErrConflict
			}
			if current.CertificateSHA256 != "" && current.CertificateSHA256 != p.CertificateHint {
				return PortableLibrary{}, library.ErrConflict
			}
		}
		p.InternalDomains = slices.Clone(p.InternalDomains)
		out.Profiles = append(out.Profiles, p)
	}
	for _, point := range draft.Config.Points {
		ref := draft.Library.PointRef(point.ID)
		if seen[ref] {
			continue
		}
		part, err := portableSnapshot(model.Config{Points: []model.AccessPoint{point}}, draft.Library)
		if err != nil {
			return PortableLibrary{}, err
		}
		out.Profiles = append(out.Profiles, part.Profiles...)
	}
	return out, out.Validate()
}
