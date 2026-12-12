package render

import (
	"fmt"
	"strings"

	"routeweaver/internal/domain"
)

// RenderWireGuardClient serializes client-owned tunnel credentials to a wg-quick
// configuration. Server connectors are independent of this client artifact.
func RenderWireGuardClient(options domain.WireGuardClientOptions) (domain.Artifact, error) {
	if err := domain.ValidateWireGuardClient(options); err != nil {
		return domain.Artifact{}, err
	}
	var config strings.Builder
	fmt.Fprintf(&config, "[Interface]\nPrivateKey = %s\nAddress = %s\n",
		options.PrivateKey, strings.Join(options.Addresses, ", "))
	if options.MTU != 0 {
		fmt.Fprintf(&config, "MTU = %d\n", options.MTU)
	}
	if len(options.DNS) > 0 {
		fmt.Fprintf(&config, "DNS = %s\n", strings.Join(options.DNS, ", "))
	}
	if options.ListenPort != 0 {
		fmt.Fprintf(&config, "ListenPort = %d\n", options.ListenPort)
	}
	for _, peer := range options.Peers {
		fmt.Fprintf(&config, "\n[Peer]\nPublicKey = %s\n", peer.PublicKey)
		if peer.PreSharedKey != "" {
			fmt.Fprintf(&config, "PresharedKey = %s\n", peer.PreSharedKey)
		}
		fmt.Fprintf(&config, "AllowedIPs = %s\nEndpoint = %s\n", strings.Join(peer.AllowedIPs, ", "), peer.Endpoint)
		if peer.PersistentKeepaliveSeconds != 0 {
			fmt.Fprintf(&config, "PersistentKeepalive = %d\n", peer.PersistentKeepaliveSeconds)
		}
	}
	return domain.Artifact{Path: "wireguard.conf", Content: config.String()}, nil
}
