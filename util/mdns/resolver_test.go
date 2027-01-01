package mdns

import (
	"net"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/dns/dnsmessage"
)

// dnsServer knows a single name and returns NXDOMAIN for all others
func dnsServer(t *testing.T, known string, ip [4]byte) string {
	t.Helper()

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { pc.Close() })

	go func() {
		b := make([]byte, 1500)
		for {
			n, addr, err := pc.ReadFrom(b)
			if err != nil {
				return
			}

			var msg dnsmessage.Message
			if msg.Unpack(b[:n]) != nil {
				continue
			}

			q := msg.Questions[0]
			res := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: msg.ID, Response: true, RecursionAvailable: true},
				Questions: msg.Questions,
			}

			switch {
			case q.Name.String() != known:
				res.RCode = dnsmessage.RCodeNameError
			case q.Type == dnsmessage.TypeA:
				res.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class},
					Body:   &dnsmessage.AResource{A: ip},
				}}
			}

			if out, err := res.Pack(); err == nil {
				_, _ = pc.WriteTo(out, addr)
			}
		}
	}()

	return pc.LocalAddr().String()
}

func exchange(t *testing.T, r *resolver, server, name string, typ dnsmessage.Type) dnsmessage.Message {
	t.Helper()

	c, err := r.dial(t.Context(), "udp", server)
	require.NoError(t, err)
	defer c.Close()

	// Go's resolver uses datagram framing for packet connections only
	require.Implements(t, (*net.PacketConn)(nil), c)

	req := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 4711, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET}},
	}
	b, err := req.Pack()
	require.NoError(t, err)

	_, err = c.Write(b)
	require.NoError(t, err)

	buf := make([]byte, 1500)
	n, err := c.Read(buf)
	require.NoError(t, err)

	var res dnsmessage.Message
	require.NoError(t, res.Unpack(buf[:n]))
	assert.Equal(t, req.ID, res.ID)
	assert.Equal(t, req.Questions, res.Questions)

	return res
}

func TestResolver(t *testing.T) {
	var queries atomic.Int32

	r := &resolver{
		cache: make(map[string]entry),
		lookup: func(name dnsmessage.Name) []netip.Addr {
			queries.Add(1)
			if name.String() == "Wallbox.local." {
				return []netip.Addr{netip.MustParseAddr("192.0.2.1")}
			}
			return nil
		},
	}

	server := dnsServer(t, "nas.local.", [4]byte{192, 0, 2, 2})

	// mDNS answers what DNS does not know
	res := exchange(t, r, server, "Wallbox.local.", dnsmessage.TypeA)
	assert.Equal(t, dnsmessage.RCodeSuccess, res.RCode)
	require.Len(t, res.Answers, 1)
	assert.Equal(t, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}}, res.Answers[0].Body)

	// host exists but has no IPv6 address, served from cache
	res = exchange(t, r, server, "Wallbox.local.", dnsmessage.TypeAAAA)
	assert.Equal(t, dnsmessage.RCodeSuccess, res.RCode)
	assert.Empty(t, res.Answers)
	assert.EqualValues(t, 1, queries.Load())

	// .local names served by DNS keep working
	res = exchange(t, r, server, "nas.local.", dnsmessage.TypeA)
	require.Len(t, res.Answers, 1)
	assert.Equal(t, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 2}}, res.Answers[0].Body)

	// unknown everywhere
	res = exchange(t, r, server, "missing.local.", dnsmessage.TypeA)
	assert.Equal(t, dnsmessage.RCodeNameError, res.RCode)

	// other domains don't use mDNS
	before := queries.Load()
	res = exchange(t, r, server, "example.org.", dnsmessage.TypeA)
	assert.Equal(t, dnsmessage.RCodeNameError, res.RCode)
	assert.Equal(t, before, queries.Load())
}

func TestResolverSilentDNS(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer pc.Close()

	r := &resolver{
		cache: make(map[string]entry),
		lookup: func(dnsmessage.Name) []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("192.0.2.1")}
		},
	}

	res := exchange(t, r, pc.LocalAddr().String(), "wallbox.local.", dnsmessage.TypeA)
	assert.Len(t, res.Answers, 1)
}

func TestParse(t *testing.T) {
	name := dnsmessage.MustNewName("wallbox.local.")

	answer := func(host string, ip byte) dnsmessage.Resource {
		return dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(host), Class: dnsmessage.ClassINET},
			Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, ip}},
		}
	}

	msg := dnsmessage.Message{
		Header:  dnsmessage.Header{Response: true},
		Answers: []dnsmessage.Resource{answer("other.local.", 1), answer("Wallbox.local.", 2)},
	}
	b, err := msg.Pack()
	require.NoError(t, err)
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("192.0.2.2")}, parse(b, name))

	// queries of other hosts are ignored
	msg.Response = false
	b, err = msg.Pack()
	require.NoError(t, err)
	assert.Empty(t, parse(b, name))
}

func TestLocalQueryLabels(t *testing.T) {
	for name, want := range map[string]bool{
		"wallbox.local.":                     true,
		"Wallbox.LOCAL.":                     true,
		"charger.example.com.cluster.local.": false,
		"charger.svc.cluster.local.":         false,
		"example.com.":                       false,
		".local.":                            false,
	} {
		msg := dnsmessage.Message{Questions: []dnsmessage.Question{{
			Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
		}}}
		b, err := msg.Pack()
		require.NoError(t, err)
		assert.Equal(t, want, localQuery(b) != nil, name)
	}
}
