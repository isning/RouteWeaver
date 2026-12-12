//go:build linux

package agent

import (
	"net"
	"os"
	"testing"
)

func TestTCPReadinessRequiresOwnedListeningSocket(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := uint64(listener.Addr().(*net.TCPAddr).Port)
	if !processOwnsListeners(os.Getpid(), expectedListenerPorts{tcp: map[uint64]int{port: 1}}) {
		t.Fatal("owned listening socket was missed")
	}
	if processOwnsListeners(os.Getppid(), expectedListenerPorts{tcp: map[uint64]int{port: 1}}) {
		t.Fatal("namespace socket was attributed to another process")
	}
	if processOwnsListeners(os.Getpid(), expectedListenerPorts{tcp: map[uint64]int{port: 2}}) {
		t.Fatal("one socket satisfied two required listeners")
	}
	dual := expectedListenerPorts{tcp: map[uint64]int{port: 1}, udp: map[uint64]int{port: 1}}
	if processOwnsListeners(os.Getpid(), dual) {
		t.Fatal("TCP socket alone satisfied dual transport readiness")
	}
	udp, err := net.ListenPacket("udp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	if !processOwnsListeners(os.Getpid(), dual) {
		t.Fatal("owned TCP and UDP sockets on the same port were missed")
	}
}
