package main

import (
	"net"
	"testing"
)

func TestListenWebRejectsNonLoopback(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0", "192.0.2.1:0", "[2001:db8::1]:0", "example.org:0", "bad-address"} {
		t.Run(addr, func(t *testing.T) {
			ln, _, err := listenWeb(addr)
			if ln != nil {
				_ = ln.Close()
				t.Fatalf("unexpected listener: %v", ln.Addr())
			}
			if err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestListenWebBindsOnlyLoopback(t *testing.T) {
	for _, addr := range []string{"localhost:0", "127.0.0.1:0", "[::1]:0"} {
		t.Run(addr, func(t *testing.T) {
			ln, bound, err := listenWeb(addr)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			a := ln.Addr().(*net.TCPAddr)
			if !a.IP.IsLoopback() || a.Port == 0 || a.String() != bound {
				t.Fatalf("bound %v, advertised %q", a, bound)
			}
		})
	}
}
