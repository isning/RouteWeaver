package httpapi

import (
	"encoding/json"
	"net/url"
	"regexp"
	"routeweaver/internal/domain"
	"strings"
)

var credentialUUID = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func redactArtifact(content string) string {
	var tree any
	if json.Unmarshal([]byte(content), &tree) != nil {
		return "[preview redaction unavailable]"
	}
	redactTree(tree)
	b, e := json.MarshalIndent(tree, "", "  ")
	if e != nil {
		return "[preview redaction unavailable]"
	}
	return string(b)
}
func redactTree(tree any) {
	switch v := tree.(type) {
	case map[string]any:
		for k, value := range v {
			key := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(k, "_", ""), "-", ""))
			secret := key == "token" || key == "psk" || key == "userkey" || key == "obfspassword" || key == "password" || key == "pass" || key == "user" || key == "passwd" || key == "username" || key == "uuid" || key == "privatekey" || key == "secretkey" || key == "secret" || key == "presharedkey" || key == "authkey" || key == "authstr" || key == "privatekeypassphrase" || key == "sshprivatekey" || key == "sshprivatekeypassphrase" || key == "shortid" || key == "shortids" || key == "headers" || key == "extraheaders" || key == "naiveheaders" || key == "apitoken" || key == "origincakey" || key == "accountkey" || key == "mackey" || key == "accesskeysecret" || key == "securitytoken" || key == "zonetoken" || key == "clientkey" || key == "clientkeypassword" || key == "statickey" || key == "cookie" || key == "pin" || key == "headerprotectionkey" || key == "tlsechkeypem" || key == "privatekeypem" || key == "certificatepem" || key == "tcphttpresponseheaders" || key == "tcphttprequestheadervalues" || key == "tcphttpresponseheadervalues"
			if key == "id" {
				s, _ := value.(string)
				secret = credentialUUID.MatchString(s)
			} else if key == "obfs" {
				_, isStr := value.(string)
				secret = isStr && v["type"] != "hysteria2"
			}
			if secret {
				switch value.(type) {
				case []any:
					v[k] = []any{"[REDACTED]"}
				default:
					v[k] = "[REDACTED]"
				}
				continue
			}
			if text, ok := value.(string); ok {
				v[k] = redactURL(text)
			} else {
				redactTree(value)
			}
		}
	case []any:
		for i, x := range v {
			if text, ok := x.(string); ok {
				v[i] = redactURL(text)
			} else {
				redactTree(x)
			}
		}
	}
}
func redactEndpoint(e domain.ClientEndpoint) domain.ClientEndpoint {
	b, _ := json.Marshal(e)
	var out domain.ClientEndpoint
	json.Unmarshal(b, &out)
	out.Connection.Username = ""
	out.Connection.Password = ""
	if out.Connection.Snell != nil {
		out.Connection.Snell.UserKey = ""
	}
	if out.Connection.ShadowTLS != nil {
		out.Connection.ShadowTLS.Password = ""
	}
	out.Connection.NaiveHeaders = nil
	out.Connection.SSHPrivateKey = ""
	out.Connection.SSHPrivateKeyPassphrase = ""
	if h := out.Connection.Hysteria2; h != nil && h.Obfs != nil {
		h.Obfs.Password = ""
	}
	if h := out.Connection.Hysteria; h != nil {
		h.Obfs = ""
	}
	out.Connection.UUID = ""
	if out.WireGuard != nil {
		out.WireGuard.PrivateKey = ""
		for i := range out.WireGuard.Peers {
			out.WireGuard.Peers[i].PreSharedKey = ""
		}
	}
	if out.Connection.Transport != nil {
		out.Connection.Transport.Headers = nil
		out.Connection.Transport.TCPHTTPResponseHeaders = nil
		out.Connection.Transport.TCPHTTPRequestHeaderValues = nil
		out.Connection.Transport.TCPHTTPResponseHeaderValues = nil
		out.Connection.Transport.Path = redactURL(out.Connection.Transport.Path)
		out.Connection.Transport.ServiceName = redactURL(out.Connection.Transport.ServiceName)
		out.Connection.Transport.Authority = redactURL(out.Connection.Transport.Authority)
		out.Connection.Transport.Host = redactURL(out.Connection.Transport.Host)
		if out.Connection.Transport.FinalMask != nil {
			if raw, err := json.Marshal(out.Connection.Transport.FinalMask); err == nil {
				var tree any
				if json.Unmarshal(raw, &tree) == nil {
					redactTree(tree)
					if raw, err = json.Marshal(tree); err == nil {
						var safe domain.FinalMaskOptions
						if json.Unmarshal(raw, &safe) == nil {
							out.Connection.Transport.FinalMask = &safe
						}
					}
				}
			}
		}
	}
	if out.Connection.Masque != nil {
		out.Connection.Masque.Headers = nil
		out.Connection.Masque.Path = redactURL(out.Connection.Masque.Path)
		out.Connection.Masque.Authority = redactURL(out.Connection.Masque.Authority)
	}
	if out.Connection.TLS != nil && out.Connection.TLS.Reality != nil {
		out.Connection.TLS.Reality.ShortID = ""
	}
	if out.OpenVPN != nil {
		out.OpenVPN.StaticKey = nil
		out.OpenVPN.StaticKeyPath = ""
		if out.OpenVPN.TLS != nil {
			out.OpenVPN.TLS.ClientKey = nil
			out.OpenVPN.TLS.ClientKeyPath = ""
			if out.OpenVPN.TLS.ControlWrap != nil {
				out.OpenVPN.TLS.ControlWrap.Key = nil
				out.OpenVPN.TLS.ControlWrap.KeyPath = ""
			}
		}
	}
	return out
}
func redactTenantRecord(kind string, raw json.RawMessage) json.RawMessage {
	switch kind {
	case "resources":
		var v ownedRuleResource
		if json.Unmarshal(raw, &v) != nil {
			return json.RawMessage(`{}`)
		}
		for i := range v.Formats {
			v.Formats[i].URL = redactURL(v.Formats[i].URL)
		}
		b, _ := json.Marshal(resourceMetadata(v))
		return b
	case "sources":
		var v Source
		if json.Unmarshal(raw, &v) != nil {
			return json.RawMessage(`{}`)
		}
		v = sourceView(v, false)
		b, _ := json.Marshal(v)
		return b
	case "profiles":
		var v Profile
		if json.Unmarshal(raw, &v) != nil {
			return json.RawMessage(`{}`)
		}
		if v.IR.NativeOverride != nil {
			v.IR.NativeOverride.Content = ""
		}
		if v.IR.Runtime.Tailscale != nil {
			ts := *v.IR.Runtime.Tailscale
			ts.AuthKey = ""
			v.IR.Runtime.Tailscale = &ts
		}
		for k, ov := range v.IR.NativeOverrides {
			if ov != nil {
				cp := *ov
				cp.Content = ""
				v.IR.NativeOverrides[k] = &cp
			}
		}
		for i := range v.IR.Endpoints {
			v.IR.Endpoints[i] = redactEndpoint(v.IR.Endpoints[i])
		}
		for i := range v.IR.Resources {
			if len(v.IR.Resources[i].Formats) > 0 {
				fmts := make([]domain.RuleResourceFormat, len(v.IR.Resources[i].Formats))
				copy(fmts, v.IR.Resources[i].Formats)
				for j := range fmts {
					fmts[j].URL = redactURL(fmts[j].URL)
				}
				v.IR.Resources[i].Formats = fmts
			}
		}
		b, _ := json.Marshal(v)
		return b
	}
	return raw
}

func redactRuleResource(r domain.RuleResource) domain.RuleResource {
	b, err := json.Marshal(r)
	if err != nil {
		return r
	}
	var out domain.RuleResource
	if json.Unmarshal(b, &out) != nil {
		return r
	}
	for j := range out.Formats {
		out.Formats[j].URL = redactURL(out.Formats[j].URL)
	}
	if out.DownloadHTTP != nil {
		out.DownloadHTTP.Headers = nil
		if out.DownloadHTTP.TLS != nil {
			out.DownloadHTTP.TLS.ClientKey = ""
		}
	}
	return out
}

func preserveRedactedURL(oldURL, incomingURL string) string {
	if oldURL == "" {
		return incomingURL
	}
	if incomingURL == "" || incomingURL == redactURL(oldURL) {
		return oldURL
	}
	return incomingURL
}

func preserveRuleResourceSecrets(old, incoming domain.RuleResource) domain.RuleResource {
	out := incoming
	if len(out.Formats) > 0 && len(old.Formats) > 0 {
		fmts := make([]domain.RuleResourceFormat, len(out.Formats))
		copy(fmts, out.Formats)
		for j := range fmts {
			var oldURL string
			for _, of := range old.Formats {
				if of.Format == fmts[j].Format && of.Location == fmts[j].Location && of.URL != "" {
					oldURL = of.URL
					break
				}
			}
			if oldURL == "" && j < len(old.Formats) {
				oldURL = old.Formats[j].URL
			}
			fmts[j].URL = preserveRedactedURL(oldURL, fmts[j].URL)
		}
		out.Formats = fmts
	}
	if out.DownloadHTTP != nil && old.DownloadHTTP != nil {
		dh := *out.DownloadHTTP
		changed := false
		if len(dh.Headers) == 0 && len(old.DownloadHTTP.Headers) > 0 {
			m := make(map[string][]string, len(old.DownloadHTTP.Headers))
			for k, v := range old.DownloadHTTP.Headers {
				m[k] = append([]string(nil), v...)
			}
			dh.Headers = m
			changed = true
		}
		if dh.TLS != nil && old.DownloadHTTP.TLS != nil && dh.TLS.ClientKey == "" && old.DownloadHTTP.TLS.ClientKey != "" {
			tlsCopy := *dh.TLS
			tlsCopy.ClientKey = old.DownloadHTTP.TLS.ClientKey
			dh.TLS = &tlsCopy
			changed = true
		}
		if changed {
			out.DownloadHTTP = &dh
		}
	}
	return out
}

// Native DNS/health-check URLs can carry credentials outside named secret keys.
// This edits only preview copies, never the renderer artifact or stored intent.
func redactURL(text string) string {
	if !strings.Contains(text, "://") && !strings.HasPrefix(text, "/") && !strings.ContainsAny(text, "?#") {
		return text
	}
	u, err := url.Parse(text)
	if err != nil {
		return "[REDACTED]"
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return text
	}
	if u.User != nil {
		u.User = url.User("[REDACTED]")
	}
	if u.RawQuery != "" {
		u.RawQuery = "[REDACTED]"
	}
	if u.Fragment != "" {
		u.Fragment = "[REDACTED]"
	}
	return u.String()
}
