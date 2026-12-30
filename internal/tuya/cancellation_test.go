package tuya

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestStatusCancellationInterruptsNegotiation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	connected := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		close(connected)
		<-release
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &Device{ID: "test", Key: "0123456789abcdef", IP: "127.0.0.1",
		Port: ln.Addr().(*net.TCPAddr).Port, Version: "3.5", Timeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() {
		_, err := d.Status(ctx)
		done <- err
	}()
	select {
	case <-connected:
	case <-time.After(2 * time.Second):
		t.Fatal("no connection")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled status unexpectedly succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not interrupt the socket")
	}
}
