//go:build linux || android

package androidcore

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func receiveTUN(ctx context.Context, request FDRequest) (_ *os.File, result error) {
	token, err := hex.DecodeString(request.Token)
	if err != nil || len(token) != 32 || request.InstanceID == "" || request.RequestID == "" || request.Epoch == 0 || request.PlanHash == "" ||
		!strings.HasPrefix(request.Socket, "connect-hub.fd.") || len(request.Socket) > 100 || strings.ContainsRune(request.Socket, 0) {
		return nil, errors.New("invalid TUN descriptor request")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", "@"+request.Socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, errors.New("descriptor channel is not a Unix socket")
	}
	deadline, _ := ctx.Deadline()
	if err := socket.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	raw, err := socket.SyscallConn()
	if err != nil {
		return nil, err
	}
	var credential *unix.Ucred
	var controlErr error
	if err := raw.Control(func(fd uintptr) {
		credential, controlErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	if controlErr != nil || credential == nil || credential.Uid != uint32(os.Getuid()) {
		return nil, errors.New("descriptor channel peer UID mismatch")
	}
	if err := json.NewEncoder(socket).Encode(request); err != nil {
		return nil, err
	}
	var received []int
	defer func() {
		for _, fd := range received {
			_ = unix.Close(fd)
		}
	}()
	var payload []byte
	for {
		data, ancillary := make([]byte, 4096), make([]byte, unix.CmsgSpace(16*4))
		var count, oobCount, flags int
		var receiveErr error
		err := raw.Read(func(fd uintptr) bool {
			count, oobCount, flags, _, receiveErr = unix.Recvmsg(int(fd), data, ancillary, unix.MSG_CMSG_CLOEXEC)
			return receiveErr != unix.EAGAIN && receiveErr != unix.EWOULDBLOCK
		})
		if err != nil {
			return nil, err
		}
		if receiveErr != nil {
			return nil, receiveErr
		}
		messages, parseErr := unix.ParseSocketControlMessage(ancillary[:oobCount])
		for _, message := range messages {
			if message.Header.Level == unix.SOL_SOCKET && message.Header.Type == unix.SCM_RIGHTS {
				rights, rightsErr := unix.ParseUnixRights(&message)
				received = append(received, rights...)
				if rightsErr != nil {
					return nil, rightsErr
				}
			} else {
				parseErr = errors.New("unexpected descriptor control message")
			}
		}
		if parseErr != nil || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || len(received) > 1 {
			return nil, errors.New("invalid ancillary descriptor payload")
		}
		if count == 0 {
			return nil, errors.New("descriptor channel closed before delivery")
		}
		payload = append(payload, data[:count]...)
		if len(payload) > 4096 {
			return nil, errors.New("descriptor header exceeds limit")
		}
		if bytes.Contains(payload, []byte{'\n'}) {
			break
		}
	}
	var header FDRequest
	if json.Unmarshal(bytes.TrimSpace(payload), &header) != nil || len(received) != 1 || header.InstanceID != request.InstanceID || header.RequestID != request.RequestID ||
		header.Epoch != request.Epoch || header.PlanHash != request.PlanHash || header.Socket != request.Socket ||
		subtle.ConstantTimeCompare([]byte(header.Token), []byte(request.Token)) != 1 {
		return nil, errors.New("descriptor transfer identity mismatch")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := received[0]
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, err
	}
	// MSG_CMSG_CLOEXEC applies close-on-exec atomically with receipt.
	stat := new(unix.Stat_t)
	if err := unix.Fstat(fd, stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFCHR {
		return nil, errors.New("descriptor is not a TUN character device")
	}
	iface, err := unix.NewIfreq("")
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlIfreq(fd, unix.TUNGETIFF, iface); err != nil || iface.Uint16()&(unix.IFF_TUN|unix.IFF_NO_PI) != unix.IFF_TUN|unix.IFF_NO_PI {
		return nil, errors.New("descriptor does not expose a packet TUN interface")
	}
	file := os.NewFile(uintptr(fd), "android-tun")
	if file == nil {
		return nil, fmt.Errorf("wrap TUN descriptor")
	}
	received = nil // file now owns the only accepted descriptor.
	return file, nil
}
