package importer

import (
	"fmt"
	"strconv"
	"strings"

	"routeweaver/internal/domain"
)

// ParseWireGuardClient parses a standalone interface file without executing
// hooks or accepting settings that the client configuration cannot preserve.
func ParseWireGuardClient(content string) (domain.WireGuardClientOptions, error) {
	if len(content) > 128*1024 {
		return domain.WireGuardClientOptions{}, fmt.Errorf("WireGuard configuration exceeds 128 KiB")
	}
	var options domain.WireGuardClientOptions
	var peer *domain.WireGuardPeer
	var seen map[string]bool
	for index, line := range strings.Split(strings.TrimPrefix(content, "\uFEFF"), "\n") {
		text, _, _ := strings.Cut(line, "#")
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if seen == nil && strings.EqualFold(text, "[Interface]") {
			seen = map[string]bool{}
			continue
		}
		if seen != nil && strings.EqualFold(text, "[Peer]") {
			options.Peers = append(options.Peers, domain.WireGuardPeer{})
			peer = &options.Peers[len(options.Peers)-1]
			seen = map[string]bool{}
			continue
		}
		rawKey, value, found := strings.Cut(text, "=")
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if seen == nil || !found || (seen[key] && key != "address" && key != "allowedips" && key != "dns") {
			return domain.WireGuardClientOptions{}, fmt.Errorf("invalid or repeated WireGuard setting on line %d", index+1)
		}
		seen[key] = true
		if err := setWireGuardField(&options, peer, key, strings.TrimSpace(value)); err != nil {
			return domain.WireGuardClientOptions{}, fmt.Errorf("WireGuard line %d: %w", index+1, err)
		}
	}
	if err := domain.ValidateWireGuardClient(options); err != nil {
		return domain.WireGuardClientOptions{}, err
	}
	return options, nil
}

func setWireGuardField(options *domain.WireGuardClientOptions, peer *domain.WireGuardPeer, key, value string) error {
	var number *int
	if peer == nil {
		switch key {
		case "privatekey":
			options.PrivateKey = value
		case "address":
			options.Addresses = append(options.Addresses, wireGuardFields(value)...)
		case "mtu":
			number = &options.MTU
		case "dns":
			options.DNS = append(options.DNS, wireGuardFields(value)...)
		case "listenport":
			number = &options.ListenPort
		default:
			return fmt.Errorf("unsupported interface setting")
		}
	} else {
		switch key {
		case "publickey":
			peer.PublicKey = value
		case "presharedkey":
			peer.PreSharedKey = value
		case "endpoint":
			peer.Endpoint = value
		case "allowedips":
			peer.AllowedIPs = append(peer.AllowedIPs, wireGuardFields(value)...)
		case "persistentkeepalive":
			if strings.EqualFold(value, "off") {
				return nil
			}
			number = &peer.PersistentKeepaliveSeconds
		default:
			return fmt.Errorf("unsupported peer setting")
		}
	}
	if number != nil {
		parsed, err := strconv.ParseUint(value, 10, 16)
		if err != nil || (key == "mtu" && parsed == 0) {
			return fmt.Errorf("invalid numeric setting")
		}
		*number = int(parsed)
	}
	return nil
}

func wireGuardFields(value string) []string {
	fields := strings.Split(value, ",")
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
	}
	return fields
}
