package managedxray

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"golang.org/x/net/dns/dnsmessage"
	"routeweaver/internal/entrypolicy"
)

func TestConfiguredDestinationDNS(t *testing.T) {
	for _, transport := range []string{"udp", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			serve := func(query []byte) []byte {
				var message dnsmessage.Message
				if err := message.Unpack(query); err != nil || len(message.Questions) != 1 {
					t.Error("invalid upstream query:", err)
					return nil
				}
				question := message.Questions[0]
				if question.Name.String() != "entry-policy.example.invalid." || question.Type != dnsmessage.TypeA {
					t.Errorf("unexpected upstream question: %+v", question)
				}
				message.Response = true
				message.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60},
					Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}},
				}}
				answer, err := message.Pack()
				if err != nil {
					t.Error(err)
				}
				return answer
			}
			var port int
			done := make(chan struct{})
			if transport == "udp" {
				server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					t.Fatal(err)
				}
				port = server.LocalAddr().(*net.UDPAddr).Port
				go func() {
					defer close(done)
					var packet [512]byte
					for {
						n, client, err := server.ReadFromUDP(packet[:])
						if err != nil {
							return
						}
						_, _ = server.WriteToUDP(serve(packet[:n]), client)
					}
				}()
				defer func() { _ = server.Close(); <-done }()
			} else {
				server, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port = server.Addr().(*net.TCPAddr).Port
				go func() {
					defer close(done)
					for {
						conn, err := server.Accept()
						if err != nil {
							return
						}
						_ = conn.SetDeadline(time.Now().Add(time.Second))
						var size [2]byte
						if _, err := io.ReadFull(conn, size[:]); err == nil {
							query := make([]byte, binary.BigEndian.Uint16(size[:]))
							if _, err := io.ReadFull(conn, query); err == nil {
								answer := serve(query)
								binary.BigEndian.PutUint16(size[:], uint16(len(answer)))
								_, _ = conn.Write(append(size[:], answer...))
							}
						}
						_ = conn.Close()
					}
				}()
				defer func() { _ = server.Close(); <-done }()
			}

			resolver := newConfiguredDestinationResolver(entrypolicy.DestinationDNS{
				Address: "127.0.0.1", Port: port, Transport: transport, AddressFamily: "ipv4",
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			destination := xnet.TCPDestination(xnet.DomainAddress("entry-policy.example.invalid"), 443)
			if _, _, err := ResolveDestination(ctx, destination, entrypolicy.DestinationPolicy{}, resolver); err == nil {
				t.Fatal("DNS configuration bypassed the private destination policy")
			}
			policy := entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
			_, resolved, err := ResolveDestination(ctx, destination, policy, resolver)
			if err != nil || resolved.Address == nil || resolved.Address.IP().String() != "127.0.0.1" {
				t.Fatalf("explicitly allowed DNS answer was not pinned: %v, %v", resolved, err)
			}
		})
	}
}
