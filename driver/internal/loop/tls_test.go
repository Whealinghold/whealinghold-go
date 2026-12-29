package loop_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/fake"
)

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestTLSAndPlain runs a plain and a TLS listener into one game loop.
func TestTLSAndPlain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan server.Event, 16)
	var addrs [2]string
	var ids atomic.Int64
	for i := range addrs {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addrs[i] = ln.Addr().String()
		if i == 1 {
			ln = server.TLSListener(ln, selfSigned(t))
		}
		go server.ServeIDs(ctx, ln, events, &ids) //nolint:errcheck // ends on cancel
	}
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, fake.New) //nolint:errcheck // fake never fails

	plain := dial(t, addrs[0])
	raw, err := tls.Dial("tcp", addrs[1], &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // self-signed test cert
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	secure := &client{raw, bufio.NewReader(raw)}

	plain.greeting(t)
	secure.greeting(t)
	plain.expect(t, "Welcome")
	secure.expect(t, "Welcome")

	secure.Write([]byte("over tls\n"))
	secure.expect(t, ": over tls")
	plain.expect(t, ": over tls") // the plain client hears the TLS one
	plain.Write([]byte("over plain\n"))
	secure.expect(t, ": over plain") // both clients are registered, so their ids differ
}
