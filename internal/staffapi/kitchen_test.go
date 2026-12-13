package staffapi

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
)

func TestKitchenPrinter(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := ln.Addr().String()
	defer ln.Close()
	data := make(chan string, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			data <- ""
			return
		}
		defer c.Close()
		b, _ := io.ReadAll(c)
		data <- string(b)
	}()
	if err := sendTicket(context.Background(), addr, "Rice"); err != nil {
		t.Fatal(err)
	}
	if b := <-data; !strings.HasPrefix(b, "\x1b@") || !strings.Contains(b, "Rice") || !strings.HasSuffix(b, "\x1dV\x00") {
		t.Fatal(b)
	}
	ln.Close()
	if sendTicket(context.Background(), addr, "Rice") == nil {
		t.Fatal("printer offline")
	}
}
