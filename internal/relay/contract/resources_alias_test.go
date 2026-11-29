package contract

import "testing"

func TestValidateRejectsSyntheticCaptureAddresses(t *testing.T) {
	base := func() *ResourceSnapshot {
		return &ResourceSnapshot{IPRules: []IPRule{{Min: "10.0.0.0", Max: "10.0.0.255", PortMin: 443, PortMax: 443, Protocol: "tcp"}}}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("baseline snapshot refused: %v", err)
	}
	cases := []struct {
		name string
		edit func(*ResourceSnapshot)
	}{
		{"rule starts inside block", func(s *ResourceSnapshot) {
			s.IPRules = append(s.IPRules, IPRule{Min: "198.19.64.0", Max: "198.19.64.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"})
		}},
		{"rule ends inside block", func(s *ResourceSnapshot) {
			s.IPRules = append(s.IPRules, IPRule{Min: "198.0.0.0", Max: "198.19.1.1", PortMin: 1, PortMax: 65535, Protocol: "tcp"})
		}},
		{"rule encloses block", func(s *ResourceSnapshot) {
			s.IPRules = append(s.IPRules, IPRule{Min: "198.0.0.0", Max: "199.255.255.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"})
		}},
		{"rule covers only resolver fake IP", func(s *ResourceSnapshot) {
			s.IPRules = append(s.IPRules, IPRule{Min: "198.18.0.0", Max: "198.18.255.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"})
		}},
		{"static DNS inside block", func(s *ResourceSnapshot) {
			s.StaticDNS = []DNSRecord{{Name: "vpn.corp.test", Addresses: []string{"198.19.64.5"}}}
		}},
		{"DNS server inside block", func(s *ResourceSnapshot) {
			s.DNSServer = "198.18.0.53"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := base()
			tc.edit(s)
			s.Normalize()
			if err := s.Validate(); err == nil {
				t.Fatalf("synthetic address was accepted: %+v", s)
			}
		})
	}
}

func TestValidateAcceptsAdjacentRanges(t *testing.T) {
	s := &ResourceSnapshot{
		IPRules: []IPRule{
			{Min: "198.17.0.0", Max: "198.17.255.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"},
			{Min: "198.20.0.0", Max: "198.20.255.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"},
		},
	}
	s.Normalize()
	if err := s.Validate(); err != nil {
		t.Fatalf("a range next to the synthetic block was refused: %v", err)
	}
}
