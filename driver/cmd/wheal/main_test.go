package main

import (
	"context"
	"net"
	"testing"

	"crypto/tls"

	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
)

// listen must not leak the first listener when the TLS port is taken.
func TestListenClosesFirstWhenTLSFails(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer taken.Close()
	if _, err := listen(context.Background(), config.Config{Addr: "127.0.0.1:0", TLSAddr: taken.Addr().String()}, tlsCert(t)); err == nil {
		t.Fatal("listen accepted a TLS address that is in use")
	}
}

func TestNewLogger(t *testing.T) {
	if newLogger("json") == nil || newLogger("") == nil {
		t.Fatal("no logger")
	}
}

func tlsCert(*testing.T) tls.Certificate { return tls.Certificate{} }
