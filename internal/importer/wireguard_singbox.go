package importer

import (
	"fmt"
	"net"
	"strconv"

	"routeweaver/internal/domain"
)

// ParseSingBoxWireGuardEndpoint imports one userspace WireGuard endpoint.
func ParseSingBoxWireGuardEndpoint(content string) (domain.WireGuardOptions, error) {
	if len(content) > 128*1024 {
		return domain.WireGuardOptions{}, fmt.Errorf("WireGuard settings exceed 128 KiB")
	}
	var endpoint struct {
		Type       string   `json:"type"`
		Tag        string   `json:"tag"`
		System     bool     `json:"system"`
		PrivateKey string   `json:"private_key"`
		Address    []string `json:"address"`
		MTU        int      `json:"mtu"`
		Peers      []struct {
			Address                    string   `json:"address"`
			Port                       uint16   `json:"port"`
			PublicKey                  string   `json:"public_key"`
			PreSharedKey               string   `json:"pre_shared_key"`
			AllowedIPs                 []string `json:"allowed_ips"`
			PersistentKeepaliveSeconds int      `json:"persistent_keepalive_interval"`
			Reserved                   []int    `json:"reserved"`
		} `json:"peers"`
	}
	if err := strictDecode([]byte(content), &endpoint); err != nil || endpoint.Type != "wireguard" {
		return domain.WireGuardOptions{}, fmt.Errorf("invalid or unsupported sing-box WireGuard endpoint")
	}
	if endpoint.System {
		return domain.WireGuardOptions{}, fmt.Errorf("disable system TUN before importing this WireGuard endpoint")
	}
	mtu := endpoint.MTU
	if mtu == 0 {
		mtu = 1408
	}
	options := domain.WireGuardOptions{PrivateKey: endpoint.PrivateKey, Addresses: endpoint.Address, MTU: mtu}
	for _, peer := range endpoint.Peers {
		options.Peers = append(options.Peers, domain.WireGuardPeer{
			PublicKey: peer.PublicKey, PreSharedKey: peer.PreSharedKey,
			Endpoint: net.JoinHostPort(peer.Address, strconv.Itoa(int(peer.Port))), AllowedIPs: peer.AllowedIPs,
			PersistentKeepaliveSeconds: peer.PersistentKeepaliveSeconds, Reserved: peer.Reserved,
		})
	}
	if err := domain.ValidateWireGuard(options); err != nil {
		return domain.WireGuardOptions{}, err
	}
	return options, nil
}
