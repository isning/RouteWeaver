package render

import (
	"fmt"
	"net"
	"reflect"
	"strconv"

	"routeweaver/internal/domain"
)

func validateWireGuardConnector(connector domain.ServerConnector, instance domain.CoreInstance) error {
	switch instance.AdapterID {
	case ServerAdapterManagedXray:
		if !IsXrayServerVersion(instance.AdapterID, instance.Version) {
			return fmt.Errorf("WireGuard is unsupported by Xray %s", instance.Version)
		}
	case ServerAdapterManagedSingBox:
		if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
			return fmt.Errorf("WireGuard is unsupported by sing-box %s", instance.Version)
		}
	default:
		return fmt.Errorf("WireGuard is unsupported by adapter %s", instance.AdapterID)
	}
	options := *connector.WireGuard
	connector.WireGuard = nil
	connector.ID = ""
	if !reflect.ValueOf(connector).IsZero() {
		return fmt.Errorf("WireGuard requires dedicated tunnel settings")
	}
	if err := domain.ValidateWireGuard(options); err != nil {
		return err
	}
	if IsXrayServerAdapter(instance.AdapterID) {
		reserved := wireGuardReservedBytes(options.Peers[0])
		for _, peer := range options.Peers[1:] {
			if wireGuardReservedBytes(peer) != reserved {
				return fmt.Errorf("Xray WireGuard peers must share the same reserved bytes")
			}
		}
	}
	return nil
}

func wireGuardReservedBytes(peer domain.WireGuardPeer) [3]int {
	var bytes [3]int
	copy(bytes[:], peer.Reserved)
	return bytes
}

func wireGuardXray(connector domain.ServerConnector) map[string]any {
	options := connector.WireGuard
	peers := make([]map[string]any, 0, len(options.Peers))
	for _, peer := range options.Peers {
		settings := map[string]any{"publicKey": peer.PublicKey, "endpoint": peer.Endpoint, "allowedIPs": peer.AllowedIPs}
		if peer.PreSharedKey != "" {
			settings["preSharedKey"] = peer.PreSharedKey
		}
		if peer.PersistentKeepaliveSeconds != 0 {
			settings["keepAlive"] = peer.PersistentKeepaliveSeconds
		}
		peers = append(peers, settings)
	}
	settings := map[string]any{"secretKey": options.PrivateKey, "address": options.Addresses, "peers": peers, "noKernelTun": true}
	if reserved := wireGuardReservedBytes(options.Peers[0]); reserved != [3]int{} {
		settings["reserved"] = reserved
	}
	if options.MTU != 0 {
		settings["mtu"] = options.MTU
	}
	return map[string]any{"protocol": "wireguard", "tag": connector.ID, "settings": settings}
}

func wireGuardSingBox(connector domain.ServerConnector) map[string]any {
	options := connector.WireGuard
	peers := make([]map[string]any, 0, len(options.Peers))
	for _, peer := range options.Peers {
		host, rawPort, _ := net.SplitHostPort(peer.Endpoint)
		port, _ := strconv.Atoi(rawPort)
		settings := map[string]any{"public_key": peer.PublicKey, "address": host, "port": port, "allowed_ips": peer.AllowedIPs}
		if len(peer.Reserved) != 0 {
			settings["reserved"] = peer.Reserved
		}
		if peer.PreSharedKey != "" {
			settings["pre_shared_key"] = peer.PreSharedKey
		}
		if peer.PersistentKeepaliveSeconds != 0 {
			settings["persistent_keepalive_interval"] = peer.PersistentKeepaliveSeconds
		}
		peers = append(peers, settings)
	}
	tunnel := map[string]any{"type": "wireguard", "tag": connector.ID, "system": false, "address": options.Addresses, "private_key": options.PrivateKey, "peers": peers}
	if options.MTU != 0 {
		tunnel["mtu"] = options.MTU
	}
	return tunnel
}
