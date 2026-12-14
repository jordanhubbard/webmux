package discovery

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv6"
)

// NodeIPv6Alternates finds bounded, on-link address hints on the same
// interface as an enrolled node's unreachable link-local route. The caller
// must verify the original TLS and node identity before retaining an address.
func NodeIPv6Alternates(parent context.Context, host, zone string, interfaces []string) []netip.Addr {
	host = strings.TrimSuffix(host, ".")
	if !strings.HasSuffix(strings.ToLower(host), ".local") {
		return nil
	}
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil
	}
	iface, err := net.InterfaceByName(zone)
	if err != nil {
		if index, parseErr := strconv.Atoi(zone); parseErr == nil {
			iface, err = net.InterfaceByIndex(index)
		}
	}
	if err != nil || (len(interfaces) > 0 && !slices.Contains(interfaces, iface.Name)) || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 {
		return nil
	}
	addresses, err := iface.Addrs()
	if err != nil {
		return nil
	}
	var prefixes []netip.Prefix
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is6() && prefix.Addr().IsGlobalUnicast() {
			prefixes = append(prefixes, prefix.Masked())
		}
	}
	if len(prefixes) == 0 {
		return nil
	}

	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return nil
	}
	socket, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6unspecified})
	if err != nil {
		return nil
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	packet := ipv6.NewPacketConn(socket)
	if prepareServiceIPv6Control(packet) != nil || packet.SetMulticastHopLimit(255) != nil {
		return nil
	}
	var nonce [2]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil
	}
	id := binary.BigEndian.Uint16(nonce[:])
	query, err := (&dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET}},
	}).Pack()
	if err != nil {
		return nil
	}
	destination := &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: mdnsPort, Zone: iface.Name}
	if _, _, err = socket.WriteMsgUDP(query, serviceSourceControl(net.IPv6unspecified, iface.Index), destination); err != nil {
		return nil
	}

	var result []netip.Addr
	buf := make([]byte, 9000)
	for len(result) < 4 {
		n, control, source, err := readServiceIPv6(packet, buf)
		if err != nil {
			break
		}
		udp, ok := source.(*net.UDPAddr)
		if !ok || udp.Port != mdnsPort || control == nil || control.IfIndex != iface.Index || control.HopLimit != 255 {
			continue
		}
		ip, ok := netip.AddrFromSlice(udp.IP)
		if !ok || !(ip.IsLinkLocalUnicast() || nodeAddressOnLink(ip, prefixes)) {
			continue
		}
		var reply dnsmessage.Message
		if reply.Unpack(buf[:n]) != nil {
			continue
		}
		for _, ip := range nodeIPv6Answers(reply, id, name, prefixes) {
			if !slices.Contains(result, ip) {
				result = append(result, ip)
			}
			if len(result) == 4 {
				break
			}
		}
	}
	return result
}

func nodeAddressOnLink(addr netip.Addr, prefixes []netip.Prefix) bool {
	return addr.Is6() && addr.IsGlobalUnicast() && slices.ContainsFunc(prefixes, func(prefix netip.Prefix) bool {
		return prefix.Contains(addr)
	})
}

func nodeIPv6Answers(reply dnsmessage.Message, id uint16, name dnsmessage.Name, prefixes []netip.Prefix) []netip.Addr {
	if !reply.Response || reply.ID != id || reply.Truncated || reply.RCode != dnsmessage.RCodeSuccess {
		return nil
	}
	var addresses []netip.Addr
	for _, answer := range reply.Answers {
		body, ok := answer.Body.(*dnsmessage.AAAAResource)
		if !ok || answer.Header.Class&^classCacheFlush != dnsmessage.ClassINET || answer.Header.TTL == 0 ||
			!strings.EqualFold(answer.Header.Name.String(), name.String()) {
			continue
		}
		if addr := netip.AddrFrom16(body.AAAA); nodeAddressOnLink(addr, prefixes) {
			addresses = append(addresses, addr)
		}
	}
	return addresses
}
