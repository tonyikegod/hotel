package edge

import (
	"bytes"
	"net"
	"testing"
)

func TestLocalAnswer(t *testing.T) {
	ips := []net.IP{net.ParseIP("192.168.4.2"), net.ParseIP("fd00::2")}
	question := []byte("\x00\x0a\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00" + hostName + "\x00\x01\x00\x01")
	for i := range question {
		if got, _ := localAnswer(question[:i], ips, false); got != nil {
			t.Fatal("short packet")
		}
	}
	msg, direct := localAnswer(question, ips, false)
	if direct || msg[7] != 1 || !bytes.HasSuffix(msg, ips[0].To4()) {
		t.Fatal(msg)
	}
	question[len(question)-3] = 28
	question[len(question)-2] = 0x80
	msg, direct = localAnswer(question, ips, false)
	if !direct || msg[7] != 1 || !bytes.HasSuffix(msg, ips[1]) {
		t.Fatal(msg)
	}
	question[5] = 2
	question = append(question, 0xc0, 12, 0, 1, 0, 1)
	msg, direct = localAnswer(question, ips, true)
	if !direct || msg[7] != 2 || msg[1] != 10 || msg[5] != 2 {
		t.Fatal(msg)
	}
	if answer, _ := localAnswer(msg, ips, false); answer != nil {
		t.Fatal("response loop")
	}
	question[13] = 'z'
	if answer, _ := localAnswer(question, ips, false); answer != nil {
		t.Fatal("wrong host")
	}
}
