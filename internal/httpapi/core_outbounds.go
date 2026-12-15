package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func redactCoreInstanceView(inst domain.CoreInstance) any {
	if inst.NativeOverride != nil {
		copied := *inst.NativeOverride
		copied.Content = ""
		copied.Redacted = true
		inst.NativeOverride = &copied
	}
	return inst
}

func normalizeAndValidateCoreDirectPolicy(inst *domain.CoreInstance) error {
	if inst.DestinationPolicy != nil {
		if len(inst.DestinationPolicy.AllowCIDRs) == 0 {
			inst.DestinationPolicy = nil
		} else if err := domain.ValidateDestinationPolicy(inst.DestinationPolicy); err != nil {
			return err
		}
	}
	if inst.DirectOutbound != nil {
		inst.DirectOutbound.BindInterface = strings.TrimSpace(inst.DirectOutbound.BindInterface)
		inst.DirectOutbound.SourceAddress = strings.TrimSpace(inst.DirectOutbound.SourceAddress)
		if inst.DirectOutbound.BindInterface == "" && inst.DirectOutbound.RoutingMark == 0 && inst.DirectOutbound.SourceAddress == "" {
			inst.DirectOutbound = nil
		} else {
			if err := domain.ValidateCoreDirectOutboundOptions(inst.DirectOutbound); err != nil {
				return err
			}
			if !render.IsSingBoxServerAdapter(inst.AdapterID) && !render.IsXrayServerAdapter(inst.AdapterID) {
				return fmt.Errorf("direct outbound socket options require managed sing-box or managed Xray")
			}
		}
	}
	if inst.XrayFreedom != nil {
		inst.XrayFreedom.DomainStrategy = strings.TrimSpace(inst.XrayFreedom.DomainStrategy)
		if inst.XrayFreedom.ProxyProtocol == 0 && inst.XrayFreedom.DomainStrategy == "" {
			inst.XrayFreedom = nil
		} else {
			if !render.IsXrayServerAdapter(inst.AdapterID) {
				return fmt.Errorf("Xray Freedom options require managed Xray")
			}
			if err := domain.ValidateXrayFreedomOptions(inst.XrayFreedom); err != nil {
				return err
			}
		}
	}
	return nil
}

func redactNodeView(node domain.Node) any {
	if node.Outbound == nil {
		return node
	}
	return serverSummary(node)
}

func redactNodeRecord(node domain.Node) domain.Node {
	if node.Outbound == nil {
		return node
	}
	raw, err := json.Marshal(serverSummary(node))
	if err != nil {
		node.Outbound = nil
		return node
	}
	var redacted domain.Node
	if json.Unmarshal(raw, &redacted) != nil {
		node.Outbound = nil
		return node
	}
	return redacted
}

func preserveServerConnectorSecrets(old, incoming domain.ServerConnector) domain.ServerConnector {
	out := incoming
	if out.Connection.Password == "" {
		out.Connection.Password = old.Connection.Password
	}
	if out.Connection.UUID == "" {
		out.Connection.UUID = old.Connection.UUID
	}
	if out.Connection.Username == "" {
		out.Connection.Username = old.Connection.Username
	}
	if out.Connection.SSHPrivateKey == "" {
		out.Connection.SSHPrivateKey = old.Connection.SSHPrivateKey
	}
	if out.Connection.SSHPrivateKeyPassphrase == "" {
		out.Connection.SSHPrivateKeyPassphrase = old.Connection.SSHPrivateKeyPassphrase
	}
	if out.Connection.Hysteria != nil && old.Connection.Hysteria != nil &&
		out.Connection.Hysteria.Obfs == "" {
		h1 := *out.Connection.Hysteria
		h1.Obfs = old.Connection.Hysteria.Obfs
		out.Connection.Hysteria = &h1
	}
	if out.Connection.Hysteria2 != nil && old.Connection.Hysteria2 != nil &&
		out.Connection.Hysteria2.Obfs != nil && old.Connection.Hysteria2.Obfs != nil &&
		out.Connection.Hysteria2.Obfs.Password == "" {
		h2 := *out.Connection.Hysteria2
		obfs := *h2.Obfs
		obfs.Password = old.Connection.Hysteria2.Obfs.Password
		h2.Obfs = &obfs
		out.Connection.Hysteria2 = &h2
	}
	if out.Connection.ShadowTLS != nil && old.Connection.ShadowTLS != nil &&
		out.Connection.ShadowTLS.Password == "" {
		st := *out.Connection.ShadowTLS
		st.Password = old.Connection.ShadowTLS.Password
		out.Connection.ShadowTLS = &st
	}
	if out.Connection.TLS != nil && old.Connection.TLS != nil &&
		out.Connection.TLS.Reality != nil && old.Connection.TLS.Reality != nil &&
		out.Connection.TLS.Reality.ShortID == "" {
		tlsCopy := *out.Connection.TLS
		reality := *tlsCopy.Reality
		reality.ShortID = old.Connection.TLS.Reality.ShortID
		tlsCopy.Reality = &reality
		out.Connection.TLS = &tlsCopy
	}
	if out.Connection.Snell != nil && old.Connection.Snell != nil &&
		out.Connection.Snell.UserKey == "" {
		snell := *out.Connection.Snell
		snell.UserKey = old.Connection.Snell.UserKey
		out.Connection.Snell = &snell
	}
	if len(out.Connection.NaiveHeaders) == 0 && len(old.Connection.NaiveHeaders) > 0 {
		m := make(map[string]string, len(old.Connection.NaiveHeaders))
		for k, v := range old.Connection.NaiveHeaders {
			m[k] = v
		}
		out.Connection.NaiveHeaders = m
	}
	if out.Connection.Masque != nil && old.Connection.Masque != nil {
		mq := *out.Connection.Masque
		changed := false
		if len(mq.Headers) == 0 && len(old.Connection.Masque.Headers) > 0 {
			m := make(map[string]string, len(old.Connection.Masque.Headers))
			for k, v := range old.Connection.Masque.Headers {
				m[k] = v
			}
			mq.Headers = m
			changed = true
		}
		if nextPath := preserveRedactedURL(old.Connection.Masque.Path, mq.Path); nextPath != mq.Path {
			mq.Path = nextPath
			changed = true
		}
		if nextAuth := preserveRedactedURL(old.Connection.Masque.Authority, mq.Authority); nextAuth != mq.Authority {
			mq.Authority = nextAuth
			changed = true
		}
		if changed {
			out.Connection.Masque = &mq
		}
	}
	if out.Connection.Transport != nil && old.Connection.Transport != nil {
		tr := *out.Connection.Transport
		changed := false
		if len(tr.Headers) == 0 && len(old.Connection.Transport.Headers) > 0 {
			m := make(map[string]string, len(old.Connection.Transport.Headers))
			for k, v := range old.Connection.Transport.Headers {
				m[k] = v
			}
			tr.Headers = m
			changed = true
		}
		if len(tr.TCPHTTPResponseHeaders) == 0 && len(old.Connection.Transport.TCPHTTPResponseHeaders) > 0 {
			m := make(map[string]string, len(old.Connection.Transport.TCPHTTPResponseHeaders))
			for k, v := range old.Connection.Transport.TCPHTTPResponseHeaders {
				m[k] = v
			}
			tr.TCPHTTPResponseHeaders = m
			changed = true
		}
		if len(tr.TCPHTTPRequestHeaderValues) == 0 && len(old.Connection.Transport.TCPHTTPRequestHeaderValues) > 0 {
			m := make(map[string][]string, len(old.Connection.Transport.TCPHTTPRequestHeaderValues))
			for k, v := range old.Connection.Transport.TCPHTTPRequestHeaderValues {
				m[k] = append([]string(nil), v...)
			}
			tr.TCPHTTPRequestHeaderValues = m
			changed = true
		}
		if len(tr.TCPHTTPResponseHeaderValues) == 0 && len(old.Connection.Transport.TCPHTTPResponseHeaderValues) > 0 {
			m := make(map[string][]string, len(old.Connection.Transport.TCPHTTPResponseHeaderValues))
			for k, v := range old.Connection.Transport.TCPHTTPResponseHeaderValues {
				m[k] = append([]string(nil), v...)
			}
			tr.TCPHTTPResponseHeaderValues = m
			changed = true
		}
		if nextPath := preserveRedactedURL(old.Connection.Transport.Path, tr.Path); nextPath != tr.Path {
			tr.Path = nextPath
			changed = true
		}
		if nextSvc := preserveRedactedURL(old.Connection.Transport.ServiceName, tr.ServiceName); nextSvc != tr.ServiceName {
			tr.ServiceName = nextSvc
			changed = true
		}
		if nextAuth := preserveRedactedURL(old.Connection.Transport.Authority, tr.Authority); nextAuth != tr.Authority {
			tr.Authority = nextAuth
			changed = true
		}
		if nextHost := preserveRedactedURL(old.Connection.Transport.Host, tr.Host); nextHost != tr.Host {
			tr.Host = nextHost
			changed = true
		}
		if tr.FinalMask != nil && old.Connection.Transport.FinalMask != nil {
			if nextFM, fmChanged := preserveFinalMaskSecrets(*old.Connection.Transport.FinalMask, *tr.FinalMask); fmChanged {
				tr.FinalMask = &nextFM
				changed = true
			}
		}
		if changed {
			out.Connection.Transport = &tr
		}
	}
	if out.WireGuard != nil && old.WireGuard != nil {
		wg := *out.WireGuard
		if wg.PrivateKey == "" {
			wg.PrivateKey = old.WireGuard.PrivateKey
		}
		if len(wg.Peers) > 0 && len(old.WireGuard.Peers) > 0 {
			oldPeers := make(map[string]domain.WireGuardPeer, len(old.WireGuard.Peers))
			for _, p := range old.WireGuard.Peers {
				oldPeers[p.PublicKey] = p
			}
			peers := make([]domain.WireGuardPeer, len(wg.Peers))
			copy(peers, wg.Peers)
			for j := range peers {
				if peers[j].PreSharedKey == "" {
					if op, found := oldPeers[peers[j].PublicKey]; found {
						peers[j].PreSharedKey = op.PreSharedKey
					}
				}
			}
			wg.Peers = peers
		}
		out.WireGuard = &wg
	}
	if out.OpenVPN != nil && old.OpenVPN != nil {
		ov := *out.OpenVPN
		if len(ov.StaticKey) == 0 && len(old.OpenVPN.StaticKey) > 0 {
			ov.StaticKey = append([]string(nil), old.OpenVPN.StaticKey...)
		}
		if ov.TLS != nil && old.OpenVPN.TLS != nil {
			tlsCopy := *ov.TLS
			if len(tlsCopy.ClientKey) == 0 && len(old.OpenVPN.TLS.ClientKey) > 0 {
				tlsCopy.ClientKey = append([]string(nil), old.OpenVPN.TLS.ClientKey...)
			}
			if tlsCopy.ControlWrap != nil && old.OpenVPN.TLS.ControlWrap != nil &&
				len(tlsCopy.ControlWrap.Key) == 0 && len(old.OpenVPN.TLS.ControlWrap.Key) > 0 {
				cw := *tlsCopy.ControlWrap
				cw.Key = append([]string(nil), old.OpenVPN.TLS.ControlWrap.Key...)
				tlsCopy.ControlWrap = &cw
			}
			ov.TLS = &tlsCopy
		}
		out.OpenVPN = &ov
	}
	if out.OpenConnect != nil && old.OpenConnect != nil {
		oc := *out.OpenConnect
		if oc.Username == "" {
			oc.Username = old.OpenConnect.Username
		}
		if oc.Password == "" {
			oc.Password = old.OpenConnect.Password
		}
		if oc.Cookie == "" {
			oc.Cookie = old.OpenConnect.Cookie
		}
		if old.OpenConnect.Token != nil {
			if oc.Token == nil {
				tok := *old.OpenConnect.Token
				oc.Token = &tok
			} else {
				tok := *oc.Token
				if tok.Secret == "" {
					tok.Secret = old.OpenConnect.Token.Secret
				}
				if tok.PIN == "" {
					tok.PIN = old.OpenConnect.Token.PIN
				}
				if tok.Password == "" {
					tok.Password = old.OpenConnect.Token.Password
				}
				oc.Token = &tok
			}
		}
		if len(oc.TLS.ClientKey) == 0 && len(old.OpenConnect.TLS.ClientKey) > 0 {
			oc.TLS.ClientKey = append([]string(nil), old.OpenConnect.TLS.ClientKey...)
		}
		if oc.TLS.ClientKeyPassword == "" {
			oc.TLS.ClientKeyPassword = old.OpenConnect.TLS.ClientKeyPassword
		}
		if len(oc.TLS.MCAKey) == 0 && len(old.OpenConnect.TLS.MCAKey) > 0 {
			oc.TLS.MCAKey = append([]string(nil), old.OpenConnect.TLS.MCAKey...)
		}
		if oc.TLS.MCAKeyPassword == "" {
			oc.TLS.MCAKeyPassword = old.OpenConnect.TLS.MCAKeyPassword
		}
		if len(oc.FormEntries) > 0 && len(old.OpenConnect.FormEntries) > 0 {
			oldForms := make(map[string]string, len(old.OpenConnect.FormEntries))
			for _, fe := range old.OpenConnect.FormEntries {
				oldForms[fe.FormID+"\x00"+fe.SubmissionKey+"\x00"+fe.Name] = fe.Value
			}
			entries := make([]domain.OpenConnectFormEntry, len(oc.FormEntries))
			copy(entries, oc.FormEntries)
			for j := range entries {
				if entries[j].Value == "" {
					if prevVal, ok := oldForms[entries[j].FormID+"\x00"+entries[j].SubmissionKey+"\x00"+entries[j].Name]; ok {
						entries[j].Value = prevVal
					}
				}
			}
			oc.FormEntries = entries
		}
		out.OpenConnect = &oc
	}
	if out.Tailscale != nil && old.Tailscale != nil {
		ts := *out.Tailscale
		if ts.AuthKey == "" {
			ts.AuthKey = old.Tailscale.AuthKey
		}
		out.Tailscale = &ts
	}
	return out
}

func preserveNodeOutboundSecrets(existing, incoming domain.Node) domain.Node {
	if incoming.Outbound == nil || existing.Outbound == nil {
		return incoming
	}
	preserved := preserveServerConnectorSecrets(*existing.Outbound, *incoming.Outbound)
	incoming.Outbound = &preserved
	return incoming
}

// resolveNodeOutboundsForProgram materializes any global external Node targets
// referenced by program's DefaultAction, Rules, Balancers, or transitive Via
// chains into prog.Connectors.
func resolveNodeOutboundsForProgram(prog *domain.ServerProgram, nodes map[string]domain.Node) error {
	have := make(map[string]bool, len(prog.Connectors))
	for _, c := range prog.Connectors {
		have[c.ID] = true
	}

	var ensure func(id string, stack map[string]bool) error
	ensure = func(id string, stack map[string]bool) error {
		if id == "" {
			return nil
		}
		if stack[id] {
			return fmt.Errorf("outbound via cycle detected at %q", id)
		}
		if have[id] {
			return nil
		}
		node, ok := nodes[id]
		if !ok {
			return fmt.Errorf("outbound target %q not found in 连接端点 or route hop", id)
		}
		c := node.ToServerConnector()
		stack[id] = true
		if c.Via != "" {
			if err := ensure(c.Via, stack); err != nil {
				return err
			}
		}
		delete(stack, id)
		prog.Connectors = append(prog.Connectors, c)
		have[id] = true
		return nil
	}

	stack := map[string]bool{}
	for _, c := range append([]domain.ServerConnector(nil), prog.Connectors...) {
		if c.Via != "" {
			stack[c.ID] = true
			if err := ensure(c.Via, stack); err != nil {
				return err
			}
			delete(stack, c.ID)
		}
	}
	if prog.DefaultAction.Kind == "forward" && prog.DefaultAction.Ref != "" {
		if err := ensure(prog.DefaultAction.Ref, stack); err != nil {
			return err
		}
	}
	for _, rule := range prog.Rules {
		if rule.Action.Kind == "forward" && rule.Action.Ref != "" {
			if err := ensure(rule.Action.Ref, stack); err != nil {
				return err
			}
		}
	}
	for _, bal := range prog.Balancers {
		for _, cid := range bal.ConnectorIDs {
			if err := ensure(cid, stack); err != nil {
				return err
			}
		}
		if bal.FallbackID != "" {
			if err := ensure(bal.FallbackID, stack); err != nil {
				return err
			}
		}
	}
	return nil
}

func isOmittedServerSecretKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
	switch normalized {
	case "token", "psk", "userkey", "username", "password", "passwd", "uuid", "privatekey", "secretkey", "secret", "cookie", "pin", "value", "clientkey", "clientkeypassword", "mcakey", "mcakeypassword", "presharedkey", "privatekeypem", "sshprivatekey", "sshprivatekeypassphrase", "privatekeypassphrase", "tlsechkeypem", "certificatepem", "shortid", "shortids", "statickey", "authkey", "authstr", "headerprotectionkey", "headers", "tcphttpresponseheaders", "tcphttprequestheadervalues", "tcphttpresponseheadervalues", "extraheaders", "naiveheaders", "apitoken", "origincakey", "accountkey", "mackey", "accesskeysecret", "securitytoken", "zonetoken":
		return true
	default:
		return false
	}
}

func preserveFinalMaskSettingsMap(oldMap, newMap map[string]any) (map[string]any, bool) {
	if len(oldMap) == 0 {
		return newMap, false
	}
	out := make(map[string]any, len(newMap)+len(oldMap))
	for k, v := range newMap {
		out[k] = v
	}
	changed := false
	for k, oldVal := range oldMap {
		curVal, exists := out[k]
		if !exists || curVal == "[REDACTED]" || curVal == "" {
			if isOmittedServerSecretKey(k) {
				raw, err := json.Marshal(oldVal)
				if err == nil {
					var cloned any
					if json.Unmarshal(raw, &cloned) == nil {
						out[k] = cloned
						changed = true
					}
				}
			}
			continue
		}
		if oldSub, ok1 := oldVal.(map[string]any); ok1 {
			if curSub, ok2 := curVal.(map[string]any); ok2 {
				if mergedSub, subChanged := preserveFinalMaskSettingsMap(oldSub, curSub); subChanged {
					out[k] = mergedSub
					changed = true
				}
			}
		}
	}
	if !changed {
		return newMap, false
	}
	return out, true
}

func preserveFinalMaskList(oldList, newList []domain.FinalMaskMask) ([]domain.FinalMaskMask, bool) {
	if len(oldList) == 0 || len(newList) == 0 {
		return newList, false
	}
	out := make([]domain.FinalMaskMask, len(newList))
	copy(out, newList)
	changed := false
	for i := range out {
		if i < len(oldList) && oldList[i].Type == out[i].Type {
			if merged, mChanged := preserveFinalMaskSettingsMap(oldList[i].Settings, out[i].Settings); mChanged {
				out[i].Settings = merged
				changed = true
			}
		}
	}
	if !changed {
		return newList, false
	}
	return out, true
}

func preserveFinalMaskSecrets(old, incoming domain.FinalMaskOptions) (domain.FinalMaskOptions, bool) {
	out := incoming
	changed := false
	if tcp, c := preserveFinalMaskList(old.TCP, out.TCP); c {
		out.TCP = tcp
		changed = true
	}
	if udp, c := preserveFinalMaskList(old.UDP, out.UDP); c {
		out.UDP = udp
		changed = true
	}
	return out, changed
}
