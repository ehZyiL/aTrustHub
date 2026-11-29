//go:build linux

package discovery

import (
	"errors"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// openMulticastSocket builds the multicast socket without netlink.
//
// net.InterfaceByName reads the kernel's link table through a NETLINK_ROUTE
// socket. Android app sandboxes may refuse that with
// "route ip+net: netlinkrib: permission denied", which broke discovery even
// though the app can join the group. SIOCGIFINDEX on an ordinary UDP socket
// returns the same index, and IP_ADD_MEMBERSHIP/IP_MULTICAST_IF accept it
// directly, so the socket never needs route information.
func openMulticastSocket(ifi Interface) (*net.UDPConn, error) {
	if ifi.Name == "" || len(ifi.Name) >= unix.IFNAMSIZ {
		return nil, errors.New("发现网卡名不合法")
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	owned := true
	defer func() {
		if owned {
			_ = unix.Close(fd)
		}
	}()
	request, err := unix.NewIfreq(ifi.Name)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFINDEX, request); err != nil {
		return nil, fmt.Errorf("解析网卡 %s：%w", ifi.Name, err)
	}
	index := int32(request.Uint32())
	if index <= 0 {
		return nil, fmt.Errorf("网卡 %s 没有可用的接口序号", ifi.Name)
	}
	// Several instances on one host share port 5353; each joins the group on
	// its own interface.
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrInet4{Port: mdnsPort}); err != nil {
		return nil, err
	}
	group := net.ParseIP(mdnsGroupIP).To4()
	if group == nil {
		return nil, errors.New("组播组地址不合法")
	}
	membership := unix.IPMreqn{Ifindex: index}
	copy(membership.Multiaddr[:], group)
	if err := unix.SetsockoptIPMreqn(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &membership); err != nil {
		return nil, fmt.Errorf("加入组播组：%w", err)
	}
	// Send on the same link the group was joined on; without this the kernel
	// picks the default multicast route, which may be another interface.
	if err := unix.SetsockoptIPMreqn(fd, unix.IPPROTO_IP, unix.IP_MULTICAST_IF, &unix.IPMreqn{Ifindex: index}); err != nil {
		return nil, fmt.Errorf("设置组播出口网卡：%w", err)
	}
	file := os.NewFile(uintptr(fd), "mdns-"+ifi.Name)
	if file == nil {
		return nil, errors.New("包装组播套接字失败")
	}
	owned = false
	defer func() { _ = file.Close() }()
	packet, err := net.FilePacketConn(file)
	if err != nil {
		return nil, err
	}
	conn, ok := packet.(*net.UDPConn)
	if !ok {
		_ = packet.Close()
		return nil, errors.New("组播套接字不是 UDP")
	}
	return conn, nil
}
