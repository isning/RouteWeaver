package domain

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// WireGuardOptions describes a userspace tunnel and its remote peers.
type WireGuardOptions struct {
	PrivateKey string          `json:"privateKey"`
	Addresses  []string        `json:"addresses"`
	MTU        int             `json:"mtu,omitempty"`
	Peers      []WireGuardPeer `json:"peers"`
}

type WireGuardPeer struct {
	PublicKey                  string   `json:"publicKey"`
	PreSharedKey               string   `json:"preSharedKey,omitempty"`
	Endpoint                   string   `json:"endpoint"`
	AllowedIPs                 []string `json:"allowedIPs"`
	PersistentKeepaliveSeconds int      `json:"persistentKeepaliveSeconds,omitempty"`
	Reserved                   []int    `json:"reserved,omitempty"`
}

func ValidateWireGuard(options WireGuardOptions) error {
	if !validWireGuardKey(options.PrivateKey) {
		return fmt.Errorf("invalid WireGuard private key")
	}
	if options.MTU != 0 && (options.MTU < 68 || options.MTU > 65535) {
		return fmt.Errorf("invalid WireGuard MTU")
	}
	if len(options.Addresses) == 0 || len(options.Peers) == 0 {
		return fmt.Errorf("WireGuard requires an interface address and a peer")
	}
	for i, address := range options.Addresses {
		if _, err := netip.ParsePrefix(address); err != nil {
			return fmt.Errorf("invalid WireGuard interface prefix at index %d", i)
		}
	}
	publicKeys := make(map[string]bool, len(options.Peers))
	prefixes := make(map[netip.Prefix]bool)
	for i, peer := range options.Peers {
		if !validWireGuardKey(peer.PublicKey) || publicKeys[peer.PublicKey] {
			return fmt.Errorf("invalid or duplicate WireGuard public key for peer %d", i+1)
		}
		publicKeys[peer.PublicKey] = true
		if peer.PreSharedKey != "" && !validWireGuardKey(peer.PreSharedKey) {
			return fmt.Errorf("invalid WireGuard pre-shared key for peer %d", i+1)
		}
		host, port, err := net.SplitHostPort(peer.Endpoint)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || portErr != nil || !validWireGuardEndpointHost(host) || number == 0 {
			return fmt.Errorf("invalid WireGuard endpoint for peer %d", i+1)
		}
		if len(peer.Reserved) != 0 && len(peer.Reserved) != 3 {
			return fmt.Errorf("WireGuard reserved field requires three bytes for peer %d", i+1)
		}
		for _, value := range peer.Reserved {
			if value < 0 || value > 255 {
				return fmt.Errorf("invalid WireGuard reserved byte for peer %d", i+1)
			}
		}
		if peer.PersistentKeepaliveSeconds < 0 || peer.PersistentKeepaliveSeconds > 65535 {
			return fmt.Errorf("invalid WireGuard keepalive for peer %d", i+1)
		}
		if len(peer.AllowedIPs) == 0 {
			return fmt.Errorf("missing WireGuard allowed prefixes for peer %d", i+1)
		}
		for _, address := range peer.AllowedIPs {
			prefix, err := netip.ParsePrefix(address)
			if err != nil || prefix != prefix.Masked() || prefixes[prefix] {
				return fmt.Errorf("invalid or duplicate WireGuard allowed prefix for peer %d", i+1)
			}
			prefixes[prefix] = true
		}
	}
	return nil
}

func validWireGuardKey(value string) bool {
	key, err := base64.StdEncoding.Strict().DecodeString(value)
	return err == nil && len(key) == 32 && base64.StdEncoding.EncodeToString(key) == value
}

func validWireGuardEndpointHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == "" && !strings.ContainsAny(host, "\r\n\t #=")
	}
	name := strings.TrimSuffix(host, ".")
	if len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-') {
				return false
			}
		}
	}
	return true
}

// WireGuardClientOptions are interface settings for a downloadable client file.
type WireGuardClientOptions struct {
	WireGuardOptions
	DNS        []string `json:"dns,omitempty"`
	ListenPort int      `json:"listenPort,omitempty"`
}

func ValidateWireGuardClient(options WireGuardClientOptions) error {
	if err := ValidateWireGuard(options.WireGuardOptions); err != nil {
		return err
	}
	for _, peer := range options.Peers {
		if len(peer.Reserved) != 0 {
			return fmt.Errorf("standard WireGuard client files do not support reserved bytes")
		}
	}
	if options.ListenPort < 0 || options.ListenPort > 65535 {
		return fmt.Errorf("invalid WireGuard listen port")
	}
	for i, server := range options.DNS {
		if !validWireGuardEndpointHost(server) {
			return fmt.Errorf("invalid WireGuard DNS address or search domain at index %d", i)
		}
	}
	return nil
}
