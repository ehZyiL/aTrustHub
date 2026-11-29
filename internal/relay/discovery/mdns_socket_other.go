//go:build !linux

package discovery

import "net"

// openMulticastSocket keeps the portable path: net.ListenMulticastUDP already
// joins the group and sets IP_MULTICAST_IF from the interface.
func openMulticastSocket(ifi Interface) (*net.UDPConn, error) {
	nif, err := net.InterfaceByName(ifi.Name)
	if err != nil {
		return nil, err
	}
	group := &net.UDPAddr{IP: net.ParseIP(mdnsGroupIP), Port: mdnsPort}
	return net.ListenMulticastUDP("udp4", nif, group)
}
