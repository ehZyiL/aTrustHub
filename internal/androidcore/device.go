package androidcore

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
)

// PacketDevice owns the received duplicate, never the Service's original fd.
// Closing the concrete device must precede packetstack.Stack.Close.
type PacketDevice struct {
	file *os.File
	once sync.Once
	err  error
}

func NewPacketDevice(file *os.File) (*PacketDevice, error) {
	if file == nil {
		return nil, errors.New("missing Android TUN descriptor")
	}
	return &PacketDevice{file: file}, nil
}

func ipv4Packet(data []byte) bool {
	if len(data) < 20 || len(data) > 65535 || data[0]>>4 != 4 {
		return false
	}
	header := int(data[0]&15) * 4
	return header >= 20 && header <= len(data) && int(binary.BigEndian.Uint16(data[2:4])) == len(data)
}

func (d *PacketDevice) ReadPacket() ([]byte, error) {
	packet := make([]byte, 65536)
	for {
		n, err := d.file.Read(packet)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, io.EOF
		}
		if ipv4Packet(packet[:n]) {
			return packet[:n], nil
		}
	}
}

func (d *PacketDevice) WritePacket(packet []byte) error {
	if !ipv4Packet(packet) {
		return errors.New("invalid IPv4 packet")
	}
	n, err := d.file.Write(packet)
	if err == nil && n != len(packet) {
		return io.ErrShortWrite
	}
	return err
}

func (d *PacketDevice) Close() error {
	d.once.Do(func() { d.err = d.file.Close() })
	return d.err
}
