package importer

import (
	"encoding/json"
	"fmt"
	"net/netip"

	"routeweaver/internal/domain"
)

// ParseXrayWireGuardSettings imports the native settings object for a WireGuard
// outbound. It preserves tunnel parameters without contacting the provider.
func ParseXrayWireGuardSettings(content string) (domain.WireGuardOptions, error) {
	if len(content) > 128*1024 {
		return domain.WireGuardOptions{}, fmt.Errorf("WireGuard settings exceed 128 KiB")
	}
	var settings struct {
		SecretKey   string   `json:"secretKey"`
		Address     []string `json:"address"`
		MTU         int      `json:"mtu"`
		Reserved    []int    `json:"reserved"`
		NoKernelTun *bool    `json:"noKernelTun"`
		Peers       []struct {
			Endpoint     string   `json:"endpoint"`
			PublicKey    string   `json:"publicKey"`
			PreSharedKey string   `json:"preSharedKey"`
			AllowedIPs   []string `json:"allowedIPs"`
			KeepAlive    int      `json:"keepAlive"`
		} `json:"peers"`
	}
	if err := strictDecode([]byte(content), &settings); err != nil {
		var outbound struct {
			Protocol string          `json:"protocol"`
			Tag      string          `json:"tag"`
			Settings json.RawMessage `json:"settings"`
		}
		if err := strictDecode([]byte(content), &outbound); err != nil || outbound.Protocol != "wireguard" {
			return domain.WireGuardOptions{}, fmt.Errorf("invalid or unsupported Xray WireGuard outbound")
		}
		if err := strictDecode(outbound.Settings, &settings); err != nil {
			return domain.WireGuardOptions{}, fmt.Errorf("invalid or unsupported Xray WireGuard settings")
		}
	}
	if settings.NoKernelTun != nil && !*settings.NoKernelTun {
		return domain.WireGuardOptions{}, fmt.Errorf("disable system TUN before importing this WireGuard outbound")
	}
	mtu := settings.MTU
	if mtu == 0 {
		mtu = 1420
	}
	options := domain.WireGuardOptions{PrivateKey: settings.SecretKey, Addresses: settings.Address, MTU: mtu}
	for i, address := range options.Addresses {
		if ip, err := netip.ParseAddr(address); err == nil && ip.Zone() == "" {
			options.Addresses[i] = netip.PrefixFrom(ip, ip.BitLen()).String()
		}
	}
	for _, peer := range settings.Peers {
		if peer.AllowedIPs == nil {
			peer.AllowedIPs = []string{"0.0.0.0/0", "::/0"}
		}
		options.Peers = append(options.Peers, domain.WireGuardPeer{
			PublicKey: peer.PublicKey, PreSharedKey: peer.PreSharedKey, Endpoint: peer.Endpoint,
			AllowedIPs: peer.AllowedIPs, PersistentKeepaliveSeconds: peer.KeepAlive, Reserved: settings.Reserved,
		})
	}
	if err := domain.ValidateWireGuard(options); err != nil {
		return domain.WireGuardOptions{}, err
	}
	return options, nil
}
