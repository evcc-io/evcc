// Package mdns adds .local hostnames to Go's built-in resolver, which release builds use instead of libc
package mdns

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sync/singleflight"
)

const (
	hitDuration  = 30 * time.Second // short, failed connections don't clear the cache
	missDuration = 5 * time.Second
)

type entry struct {
	addrs   []netip.Addr
	expires time.Time
}

type resolver struct {
	lookup func(name dnsmessage.Name) []netip.Addr
	group  singleflight.Group

	mu    sync.Mutex
	cache map[string]entry
}

// Register hooks mDNS into the default resolver. It has no effect where the system resolver is used.
func Register() {
	r := &resolver{lookup: query, cache: make(map[string]entry)}
	net.DefaultResolver.Dial = r.dial
}

// dial connects to the DNS server and intercepts queries for .local names
func (r *resolver) dial(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}

	if uc, ok := c.(*net.UDPConn); ok {
		return &conn{UDPConn: uc, resolver: r}, nil
	}

	return c, nil
}

// resolve returns the cached or queried addresses, simultaneous A and AAAA lookups share one query
func (r *resolver) resolve(name dnsmessage.Name) []netip.Addr {
	key := strings.ToLower(name.String())

	res, _, _ := r.group.Do(key, func() (any, error) {
		r.mu.Lock()
		e, ok := r.cache[key]
		r.mu.Unlock()

		if ok && time.Now().Before(e.expires) {
			return e.addrs, nil
		}

		addrs := r.lookup(name)

		ttl := hitDuration
		if len(addrs) == 0 {
			ttl = missDuration
		}

		r.mu.Lock()
		r.cache[key] = entry{addrs: addrs, expires: time.Now().Add(ttl)}
		r.mu.Unlock()

		return addrs, nil
	})

	return res.([]netip.Addr)
}

// conn is the connection to the DNS server for a single query.
// Embedding UDPConn retains net.PacketConn which the resolver needs to detect datagrams.
type conn struct {
	*net.UDPConn
	resolver *resolver
	local    *dnsmessage.Message // pending .local query
}

func (c *conn) Write(b []byte) (int, error) {
	c.local = localQuery(b)
	return c.UDPConn.Write(b)
}

// Read returns the first positive answer from DNS or mDNS, or else the DNS result
func (c *conn) Read(b []byte) (int, error) {
	if c.local == nil {
		return c.UDPConn.Read(b)
	}

	msg := *c.local
	c.local = nil

	type result struct {
		data []byte
		err  error
	}

	dns := make(chan result, 1)
	go func() {
		buf := make([]byte, len(b))
		n, err := c.UDPConn.Read(buf)
		dns <- result{buf[:n], err}
	}()

	mdns := make(chan []byte, 1)
	go func() {
		mdns <- reply(msg, c.resolver.resolve(msg.Questions[0].Name))
	}()

	var res result
	for range 2 {
		select {
		case res = <-dns:
			if res.err == nil && hasAnswer(res.data) {
				return copy(b, res.data), nil
			}
		case data := <-mdns:
			if data != nil {
				return copy(b, data), nil
			}
		}
	}

	return copy(b, res.data), res.err
}

// localQuery returns the parsed message if it asks for the address of a single-label .local name.
// Multi-label names are search domain expansions (host.example.com.cluster.local.) and must not wait for mDNS.
func localQuery(b []byte) *dnsmessage.Message {
	var msg dnsmessage.Message
	if err := msg.Unpack(b); err != nil || len(msg.Questions) != 1 {
		return nil
	}

	q := msg.Questions[0]
	if q.Type != dnsmessage.TypeA && q.Type != dnsmessage.TypeAAAA {
		return nil
	}

	host, ok := strings.CutSuffix(strings.ToLower(q.Name.String()), ".local.")
	if !ok || host == "" || strings.Contains(host, ".") {
		return nil
	}

	return &msg
}

func hasAnswer(b []byte) bool {
	var msg dnsmessage.Message
	return msg.Unpack(b) == nil && msg.RCode == dnsmessage.RCodeSuccess && len(msg.Answers) > 0
}

// reply creates the DNS response, or nil if the host was not found.
// AAAA is answered without addresses since only IPv4 is queried.
func reply(msg dnsmessage.Message, addrs []netip.Addr) []byte {
	if len(addrs) == 0 {
		return nil
	}

	msg.Response = true
	msg.RecursionAvailable = true // otherwise ignored by Go's resolver if there are no answers
	msg.Additionals = nil

	if q := msg.Questions[0]; q.Type == dnsmessage.TypeA {
		for _, addr := range addrs {
			msg.Answers = append(msg.Answers, dnsmessage.Resource{
				Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class},
				Body:   &dnsmessage.AResource{A: addr.As4()},
			})
		}
	}

	b, err := msg.Pack()
	if err != nil {
		return nil
	}

	return b
}
