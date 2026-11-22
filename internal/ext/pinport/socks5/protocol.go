package socks5

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
)

const (
	version         = 0x05
	methodNoAuth    = 0x00
	methodUserPass  = 0x02
	methodRejected  = 0xff
	authVersion     = 0x01
	authSuccess     = 0x00
	authFailure     = 0x01
	commandConnect  = 0x01
	addressIPv4     = 0x01
	addressDomain   = 0x03
	addressIPv6     = 0x04
	replySuccess    = 0x00
	replyFailure    = 0x01
	replyRejected   = 0x02
	replyBadCommand = 0x07
	replyBadAddress = 0x08
)

func readGreeting(r io.Reader) ([]byte, bool) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || header[0] != version {
		return nil, false
	}
	methods := make([]byte, header[1])
	_, err := io.ReadFull(r, methods)
	return methods, err == nil
}

func negotiate(w io.Writer, methods []byte, admitted bool, token string) byte {
	selected := byte(methodNoAuth)
	if token != "" {
		selected = methodUserPass
	}
	if !admitted || !slices.Contains(methods, selected) {
		selected = methodRejected
	}
	if _, err := w.Write([]byte{version, selected}); err != nil {
		return methodRejected
	}
	return selected
}

func authenticate(w io.Writer, r io.Reader, limiter *AuthLimiter, ip netip.Addr, token string) bool {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return false
	}
	if header[0] != authVersion {
		limiter.authenticate(ip, nil, token)
		_, _ = w.Write([]byte{authVersion, authFailure})
		return false
	}

	var credentials [255]byte
	if _, err := io.ReadFull(r, credentials[:header[1]]); err != nil {
		return false
	}
	var length [1]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return false
	}
	password := credentials[:length[0]]
	if _, err := io.ReadFull(r, password); err != nil {
		return false
	}
	if !limiter.authenticate(ip, password, token) {
		_, _ = w.Write([]byte{authVersion, authFailure})
		return false
	}
	_, err := w.Write([]byte{authVersion, authSuccess})
	return err == nil
}

func readRequest(r io.Reader) (target string, reply byte, err error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return "", replyFailure, err
	}
	if header[0] != version || header[2] != 0 {
		return "", replyFailure, nil
	}
	if header[1] != commandConnect {
		return "", replyBadCommand, nil
	}

	var host string
	switch header[3] {
	case addressIPv4:
		var ip [4]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", replyFailure, err
		}
		host = netip.AddrFrom4(ip).String()
	case addressIPv6:
		var ip [16]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", replyFailure, err
		}
		host = netip.AddrFrom16(ip).String()
	case addressDomain:
		var length [1]byte
		if _, err := io.ReadFull(r, length[:]); err != nil {
			return "", replyFailure, err
		}
		if length[0] == 0 {
			return "", replyFailure, nil
		}
		domain := make([]byte, length[0])
		if _, err := io.ReadFull(r, domain); err != nil {
			return "", replyFailure, err
		}
		host = string(domain)
	default:
		return "", replyBadAddress, nil
	}

	var port [2]byte
	if _, err := io.ReadFull(r, port[:]); err != nil {
		return "", replyFailure, err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port[:])))), replySuccess, nil
}

func writeReply(w io.Writer, code byte, bound net.Addr) error {
	reply := []byte{version, code, 0, addressIPv4, 0, 0, 0, 0, 0, 0}
	if tcp, ok := bound.(*net.TCPAddr); ok && tcp != nil {
		addr := tcp.AddrPort()
		ip := addr.Addr().Unmap()
		switch {
		case ip.Is4():
			copy(reply[4:8], ip.AsSlice())
			binary.BigEndian.PutUint16(reply[8:], addr.Port())
		case ip.Is6():
			reply[3] = addressIPv6
			reply = append(reply[:4], ip.AsSlice()...)
			reply = binary.BigEndian.AppendUint16(reply, addr.Port())
		}
	}
	_, err := w.Write(reply)
	return err
}
