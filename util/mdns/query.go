package mdns

import (
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	queryTimeout = time.Second
	queryResend  = 300 * time.Millisecond // multicast is unreliable on Wi-Fi
)

var multicastAddr = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// query sends a one-shot multicast query (RFC 6762 section 5.1) on all interfaces and returns the first answer.
// Responders reply by unicast since the source port is not 5353.
func query(name dnsmessage.Name) []netip.Addr {
	msg := dnsmessage.Message{
		Questions: []dnsmessage.Question{{
			Name:  name,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
		}},
	}

	b, err := msg.Pack()
	if err != nil {
		return nil
	}

	ifAddrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}

	deadline := time.Now().Add(queryTimeout)

	var conns []*net.UDPConn
	for _, a := range ifAddrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() {
			continue
		}

		// binding to the address selects the outgoing interface
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ipnet.IP})
		if err != nil {
			continue
		}
		defer conn.Close()

		_ = conn.SetDeadline(deadline)
		conns = append(conns, conn)
	}

	if len(conns) == 0 {
		return nil
	}

	res := make(chan []netip.Addr, len(conns))
	for _, conn := range conns {
		go func() {
			res <- receive(conn, name)
		}()
	}

	send := func() {
		for _, conn := range conns {
			_, _ = conn.WriteToUDP(b, multicastAddr)
		}
	}
	send()

	resend := time.NewTicker(queryResend)
	defer resend.Stop()

	for pending := len(conns); pending > 0; {
		select {
		case addrs := <-res:
			if len(addrs) > 0 {
				return addrs
			}
			pending--
		case <-resend.C:
			send()
		}
	}

	return nil
}

// receive reads until a matching answer arrives or the connection is closed or times out
func receive(conn *net.UDPConn, name dnsmessage.Name) []netip.Addr {
	b := make([]byte, 9000) // maximum mDNS message size
	for {
		n, _, err := conn.ReadFromUDP(b)
		if err != nil {
			return nil
		}

		if addrs := parse(b[:n], name); len(addrs) > 0 {
			return addrs
		}
	}
}

// parse returns the IPv4 addresses of the given host
func parse(b []byte, name dnsmessage.Name) []netip.Addr {
	var msg dnsmessage.Message
	if err := msg.Unpack(b); err != nil || !msg.Response {
		return nil
	}

	var res []netip.Addr
	for _, r := range msg.Answers {
		if a, ok := r.Body.(*dnsmessage.AResource); ok && strings.EqualFold(r.Header.Name.String(), name.String()) {
			res = append(res, netip.AddrFrom4(a.A))
		}
	}

	return res
}
