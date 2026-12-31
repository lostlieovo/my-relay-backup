package main

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
)

// Minimal VLESS (TCP only) request parsing.
//
// Wire format of a VLESS request header:
//   version(1)=0 | uuid(16) | addonLen(1) | addons(addonLen) |
//   command(1: 1=TCP, 2=UDP) | port(2, big endian) |
//   addrType(1: 1=IPv4, 2=domain, 3=IPv6) | address
// Response header: version(1)=0 | addonLen(1)=0, then raw payload.

var (
	ErrBadVersion = errors.New("vless: unsupported version")
	ErrBadUUID    = errors.New("vless: uuid mismatch")
	ErrUDP        = errors.New("vless: UDP not supported (TCP only)")
)

// ParseUUID parses a canonical UUID string into 16 bytes.
func ParseUUID(s string) ([16]byte, error) {
	var out [16]byte
	hex := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' {
			continue
		}
		hex = append(hex, c)
	}
	if len(hex) != 32 {
		return out, fmt.Errorf("vless: uuid %q is not 32 hex digits", s)
	}
	for i := 0; i < 16; i++ {
		hi, err1 := fromHex(hex[2*i])
		lo, err2 := fromHex(hex[2*i+1])
		if err1 != nil || err2 != nil {
			return out, fmt.Errorf("vless: uuid %q contains non-hex characters", s)
		}
		out[i] = hi<<4 | lo
	}
	return out, nil
}

func fromHex(c byte) (byte, error) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', nil
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, nil
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, nil
	}
	return 0, errors.New("not hex")
}

// readVLESSHeader reads and validates one VLESS request header from r and
// returns the destination "host:port" to dial. Payload bytes after the
// header are left unread in r.
func readVLESSHeader(r io.Reader, wantUUID [16]byte) (string, error) {
	var head [1 + 16 + 1]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", err
	}
	if head[0] != 0 {
		return "", ErrBadVersion
	}
	if subtle.ConstantTimeCompare(head[1:17], wantUUID[:]) != 1 {
		return "", ErrBadUUID
	}
	addonLen := int(head[17])
	if addonLen > 0 {
		if _, err := io.CopyN(io.Discard, r, int64(addonLen)); err != nil {
			return "", err
		}
	}
	var cmdPort [1 + 2 + 1]byte
	if _, err := io.ReadFull(r, cmdPort[:]); err != nil {
		return "", err
	}
	if cmdPort[0] != 1 { // 1 = TCP; 2 = UDP (rejected by design)
		return "", ErrUDP
	}
	port := binary.BigEndian.Uint16(cmdPort[1:3])
	addrType := cmdPort[3]

	var host string
	switch addrType {
	case 1: // IPv4
		var b [4]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		host = net.IP(b[:]).String()
	case 3: // IPv6
		var b [16]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return "", err
		}
		host = net.IP(b[:]).String()
	case 2: // domain
		var lb [1]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return "", err
		}
		name := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(r, name); err != nil {
			return "", err
		}
		host = string(name)
	default:
		return "", fmt.Errorf("vless: unknown address type %d", addrType)
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

func writeVLESSResponse(w io.Writer) error {
	_, err := w.Write([]byte{0, 0})
	return err
}
