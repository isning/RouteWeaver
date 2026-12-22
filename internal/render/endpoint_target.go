package render

import (
	"fmt"
	"net/url"
	"routeweaver/internal/domain"
	"strconv"
	"strings"
)

// validateOutboundTarget is shared by legacy chain previews and scoped adapters.
// Target restrictions must fail before native emission, never omit user intent.
func validateOutboundTarget(c domain.Connection, target string) error {
	if c.Transport != nil && c.Transport.FinalMask != nil && target != "xray" {
		return fmt.Errorf("FINALMASK_TARGET_UNSUPPORTED: select Xray")
	}
	if c.ShadowTLS != nil {
		return fmt.Errorf("use separate named connectors for a ShadowTLS server path")
	}
	if err := domain.ValidateConnection(c); err != nil {
		return err
	}
	if c.Transport != nil && (c.Transport.TCPHTTPStatus != 0 || len(c.Transport.TCPHTTPResponseHeaders) != 0 || len(c.Transport.TCPHTTPResponseHeaderValues) != 0) {
		return fmt.Errorf("TCP HTTP response settings belong to a listener")
	}
	if c.Multiplex != nil && target != "sing-box" {
		return fmt.Errorf("OUTBOUND_MULTIPLEX_UNSUPPORTED: select sing-box")
	}
	if c.UDPOverTCPVersion != 0 && target == "xray" {
		return fmt.Errorf("UDP_OVER_TCP_UNSUPPORTED: select sing-box or Mihomo Shadowsocks")
	}
	switch target {
	case "xray":
		if c.ShadowsocksPlugin != nil {
			return fmt.Errorf("SHADOWSOCKS_PLUGIN_TARGET_UNSUPPORTED: select sing-box or Mihomo")
		}
		if !has((Xray{}).Capability().Protocols, c.Protocol) {
			return fmt.Errorf("PROTOCOL_UNSUPPORTED: selected Xray target")
		}
		if c.PacketEncoding != "" {
			return fmt.Errorf("XRAY_PACKET_ENCODING_UNVERIFIED: explicit packet encoding cannot be omitted")
		}
		return validateXraySecurity(c, false)
	case "sing-box":
		return validateClientConnection(c, (SingBoxClient{}).ClientCapability())
	case "mihomo":
		return validateClientConnection(c, (MihomoClient{}).ClientCapability())
	case "surge":
		return validateClientConnection(c, (SurgeClient{}).ClientCapability())
	case "loon":
		return validateClientConnection(c, (LoonClient{}).ClientCapability())
	case "quanx":
		return validateClientConnection(c, (QuanXClient{}).ClientCapability())
	case "shadowrocket":
		return validateClientConnection(c, (ShadowrocketClient{}).ClientCapability())
	}
	return fmt.Errorf("TARGET_UNSUPPORTED: outbound target not registered")
}

func validateClientConnection(c domain.Connection, capability ClientCapability) error {
	if capability.AdapterID == "xray" {
		return validateOutboundTarget(c, capability.AdapterID)
	}
	if c.Protocol == "openvpn" {
		if capability.AdapterID != "sing-box" {
			return fmt.Errorf("OPENVPN_TARGET_UNSUPPORTED: select sing-box")
		}
		return domain.ValidateClientEndpointConnection(domain.ClientEndpoint{
			Connection: c,
			OpenVPN:    &domain.OpenVPNClientOptions{},
		})
	}
	if c.ShadowTLS != nil && capability.AdapterID != "sing-box" {
		return fmt.Errorf("ShadowTLS wrapping requires a sing-box client")
	}
	if c.Transport != nil && c.Transport.FinalMask != nil && capability.AdapterID != "xray" {
		return fmt.Errorf("FINALMASK_TARGET_UNSUPPORTED: select Xray")
	}
	if c.UDPOverTCPVersion != 0 && capability.AdapterID != "sing-box" &&
		(capability.AdapterID != "mihomo" || c.Protocol != "shadowsocks") {
		return fmt.Errorf("UDP_OVER_TCP_UNSUPPORTED: select sing-box or Mihomo Shadowsocks")
	}
	if c.Multiplex != nil && capability.AdapterID != "sing-box" {
		return fmt.Errorf("OUTBOUND_MULTIPLEX_UNSUPPORTED: select sing-box")
	}
	if err := domain.ValidateConnection(c); err != nil {
		return err
	}
	if c.Transport != nil && c.Transport.TCPHTTPHeader {
		return fmt.Errorf("raw TCP HTTP header requires Xray")
	}
	if c.Transport != nil && c.Transport.Type == "mkcp" {
		return fmt.Errorf("MKCP_TRANSPORT_TARGET_UNSUPPORTED: select a current stock Xray deployment")
	}
	if c.Transport != nil && c.Transport.Type == "http" && capability.AdapterID != "sing-box" {
		return fmt.Errorf("HTTP_TRANSPORT_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.Transport != nil && c.Transport.Type == "quic" && capability.AdapterID != "sing-box" {
		return fmt.Errorf("QUIC_TRANSPORT_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.Transport != nil && c.Transport.Type == "xhttp" {
		return fmt.Errorf("XHTTP_TARGET_UNSUPPORTED: select an Xray server target")
	}
	if c.Transport != nil && c.Transport.GRPCMultiMode && capability.AdapterID != "xray" {
		return fmt.Errorf("GRPC_MULTI_MODE_UNSUPPORTED: select Xray")
	}
	if c.Transport != nil && c.Transport.GRPCKeepalive != nil && capability.AdapterID != "sing-box" {
		return fmt.Errorf("GRPC_KEEPALIVE_TARGET_UNSUPPORTED: select Xray or sing-box")
	}
	if c.Transport != nil && (c.Transport.HTTPIdleTimeoutSeconds != 0 || c.Transport.HTTPPingTimeoutSeconds != 0) && capability.AdapterID != "sing-box" {
		return fmt.Errorf("HTTP_TRANSPORT_TIMEOUT_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.TLS != nil && c.TLS.HasSingBoxAdvancedOptions() && capability.AdapterID != "sing-box" {
		return fmt.Errorf("TLS_ADVANCED_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.Transport != nil && c.Transport.Authority != "" {
		return fmt.Errorf("GRPC_AUTHORITY_UNSUPPORTED: selected client target cannot preserve authority")
	}
	if !has(capability.Protocols, c.Protocol) {
		return fmt.Errorf("PROTOCOL_UNSUPPORTED: selected client target")
	}
	if c.TLS != nil && c.TLS.Fingerprint != "" && !has(capability.TLSFingerprints, strings.ToLower(c.TLS.Fingerprint)) {
		return fmt.Errorf("TLS_FINGERPRINT_UNSUPPORTED: selected client target")
	}
	return nil
}

// REALITY uses its own native settings, not ordinary TLS settings. This guard
// also applies to listeners; SNI/fingerprint remain published-client hints.
func validateXraySecurity(c domain.Connection, listener bool) error {
	if c.Transport != nil && c.Transport.Type == "http" {
		return fmt.Errorf("HTTP_TRANSPORT_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.TLS != nil && c.TLS.HasSingBoxAdvancedOptions() {
		return fmt.Errorf("TLS_ADVANCED_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.Transport != nil && c.Transport.Type == "quic" {
		return fmt.Errorf("QUIC_TRANSPORT_TARGET_UNSUPPORTED: select sing-box")
	}
	if c.Transport != nil && c.Transport.MaxEarlyData != 0 {
		if listener {
			return fmt.Errorf("XRAY_WEBSOCKET_EARLY_DATA_UNSUPPORTED: selected Xray adapter does not preserve this option")
		}
		if _, err := xrayWebSocketPath(c.Transport); err != nil {
			return err
		}
	}
	if c.TLS == nil || c.TLS.Reality == nil {
		return nil
	}
	if len(c.TLS.ALPN) > 0 {
		return fmt.Errorf("XRAY_REALITY_ALPN_UNSUPPORTED: cannot preserve explicit ALPN")
	}
	if c.Transport != nil && c.Transport.Type != "tcp" && c.Transport.Type != "grpc" && c.Transport.Type != "xhttp" {
		return fmt.Errorf("XRAY_REALITY_TRANSPORT_UNSUPPORTED: use TCP, gRPC or XHTTP with REALITY")
	}
	return nil
}

func xrayWebSocketPath(transport *domain.TransportOptions) (string, error) {
	if transport.MaxEarlyData == 0 {
		return transport.Path, nil
	}
	if transport.Type != "ws" || transport.MaxEarlyData < 0 || transport.MaxEarlyData > 65535 ||
		!strings.EqualFold(transport.EarlyDataHeaderName, "Sec-WebSocket-Protocol") {
		return "", fmt.Errorf("XRAY_WEBSOCKET_EARLY_DATA_UNSUPPORTED: Xray requires Sec-WebSocket-Protocol")
	}
	path, err := url.Parse(transport.Path)
	if err != nil {
		return "", fmt.Errorf("XRAY_WEBSOCKET_PATH_INVALID: early data requires a valid WebSocket path")
	}
	query, err := url.ParseQuery(path.RawQuery)
	if err != nil || query.Has("ed") {
		return "", fmt.Errorf("XRAY_WEBSOCKET_PATH_INVALID: configure early data outside the WebSocket path")
	}
	query.Set("ed", strconv.Itoa(transport.MaxEarlyData))
	path.RawQuery = query.Encode()
	return path.String(), nil
}
