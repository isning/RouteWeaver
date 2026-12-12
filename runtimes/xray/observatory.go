package managedxray

import (
	"context"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	xobs "github.com/xtls/xray-core/app/observatory"
	xburst "github.com/xtls/xray-core/app/observatory/burst"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"google.golang.org/protobuf/proto"
)

const (
	defaultObservatoryProbeURL      = "https://www.google.com/generate_204"
	defaultBurstObservatoryProbeURL = "https://connectivitycheck.gstatic.com/generate_204"
)

var (
	observatoryConfigType      = serial.GetMessageType((*xobs.Config)(nil))
	burstObservatoryConfigType = serial.GetMessageType((*xburst.Config)(nil))
)

type observatoryProbeTarget struct {
	selectors []string
	isIP      bool
	ip        netip.Addr
	host      string
	port      xnet.Port
}

func collectObservatoryProbes(c *core.Config) ([]observatoryProbeTarget, map[string]bool) {
	outboundTags := map[string]bool{}
	for _, out := range c.Outbound {
		if out != nil && out.Tag != "" {
			outboundTags[out.Tag] = true
		}
	}
	var targets []observatoryProbeTarget
	addTarget := func(selectors []string, rawURL, fallbackURL string) {
		cleanSelectors := nonEmptySelectors(selectors)
		if len(cleanSelectors) == 0 {
			return
		}
		targetURL := strings.TrimSpace(rawURL)
		if targetURL == "" {
			targetURL = fallbackURL
		}
		parsed, ok := parseObservatoryProbeURL(targetURL)
		if !ok {
			return
		}
		parsed.selectors = cleanSelectors
		targets = append(targets, parsed)
	}
	for _, app := range c.App {
		if app == nil {
			continue
		}
		switch app.Type {
		case observatoryConfigType:
			var cfg xobs.Config
			if proto.Unmarshal(app.Value, &cfg) == nil {
				addTarget(cfg.SubjectSelector, cfg.ProbeUrl, defaultObservatoryProbeURL)
			}
		case burstObservatoryConfigType:
			var cfg xburst.Config
			if proto.Unmarshal(app.Value, &cfg) == nil {
				rawDest := ""
				if cfg.PingConfig != nil {
					rawDest = cfg.PingConfig.Destination
				}
				addTarget(cfg.SubjectSelector, rawDest, defaultBurstObservatoryProbeURL)
			}
		}
	}
	return targets, outboundTags
}

func nonEmptySelectors(selectors []string) []string {
	out := make([]string, 0, len(selectors))
	for _, s := range selectors {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseObservatoryProbeURL(rawURL string) (observatoryProbeTarget, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return observatoryProbeTarget{}, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return observatoryProbeTarget{}, false
	}
	hostname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if hostname == "" {
		return observatoryProbeTarget{}, false
	}
	portNum := uint64(443)
	if scheme == "http" {
		portNum = 80
	}
	if portText := u.Port(); portText != "" {
		portNum, err = strconv.ParseUint(portText, 10, 16)
		if err != nil || portNum == 0 {
			return observatoryProbeTarget{}, false
		}
	}
	target := observatoryProbeTarget{port: xnet.Port(portNum)}
	if ip, err := netip.ParseAddr(hostname); err == nil {
		target.isIP = true
		target.ip = ip.Unmap()
		if !target.ip.IsValid() || target.ip.Zone() != "" {
			return observatoryProbeTarget{}, false
		}
	} else {
		target.host = hostname
	}
	return target, true
}

func matchesSelectorPrefix(tag string, selectors []string) bool {
	for _, prefix := range selectors {
		if prefix != "" && strings.HasPrefix(tag, prefix) {
			return true
		}
	}
	return false
}

// isAuthorizedObservatoryProbe reports whether dst is an internal Xray observatory
// or burstObservatory health probe matching a configured outbound selector prefix
// and probe URL target, with no client inbound session on the context.
func (r *Runtime) isAuthorizedObservatoryProbe(ctx context.Context, dst xnet.Destination) bool {
	if len(r.observatoryProbes) == 0 || session.InboundFromContext(ctx) != nil {
		return false
	}
	if dst.Network != xnet.Network_TCP || dst.Address == nil || dst.Port == 0 {
		return false
	}
	forcedTag := session.GetForcedOutboundTagFromContext(ctx)
	if forcedTag == "" || !r.outboundTags[forcedTag] {
		return false
	}
	for _, target := range r.observatoryProbes {
		if dst.Port != target.port || !matchesSelectorPrefix(forcedTag, target.selectors) {
			continue
		}
		if target.isIP {
			if dst.Address.Family().IsIP() {
				ip, ok := netip.AddrFromSlice(dst.Address.IP())
				if ok && ip.Unmap() == target.ip {
					return true
				}
			}
			continue
		}
		if dst.Address.Family().IsDomain() {
			host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(dst.Address.Domain()), "."))
			if host != "" && host == target.host {
				return true
			}
		}
	}
	return false
}
