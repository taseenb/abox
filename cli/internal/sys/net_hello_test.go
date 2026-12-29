package sys

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestHelloReadsOneLineAndGivesUpAtItsLimit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	says := make(chan string, 2)
	says <- "SSH-2.0-test\r\nmore\n"
	says <- "" // the second one is silent
	go func() {
		for line := range says {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = conn.Write([]byte(line))
		}
	}()
	if line, err := (OSNet{}).Hello(context.Background(), ln.Addr().String()); err != nil || line != "SSH-2.0-test" {
		t.Fatalf("%q %v", line, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if line, err := (OSNet{}).Hello(ctx, ln.Addr().String()); err == nil {
		t.Fatalf("a server that says nothing answered %q", line)
	}
}
