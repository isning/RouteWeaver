package httpapi

import (
	"encoding/json"
	"log"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

func (h *server) defaultTargetForProfile(p Profile) render.Target {
	if p.IR.NativeOverride != nil && p.IR.NativeOverride.Target.AdapterID != "" && p.IR.NativeOverride.Target.Version != "" {
		return render.Target{
			AdapterID: p.IR.NativeOverride.Target.AdapterID,
			Version:   p.IR.NativeOverride.Target.Version,
		}
	}
	hasSingBoxOnly := false
	for _, ep := range p.IR.Endpoints {
		switch ep.Connection.Protocol {
		case "wireguard", "openvpn", "naive", "ssh", "socks4", "socks4a":
			hasSingBoxOnly = true
		}
	}
	hasMihomoOnlyGroup := false
	for _, g := range p.IR.Groups {
		if g.Kind == "fallback" || g.Kind == "load-balance" {
			hasMihomoOnlyGroup = true
		}
	}
	if hasSingBoxOnly && !hasMihomoOnlyGroup {
		return render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
	}
	delivery, _, err := h.readSubscriptionDelivery()
	if err == nil {
		return delivery.defaultClientTarget()
	}
	return render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
}

func (h *server) isSoleProfileOutput(owner, profileID, outputID string, reader *templateInputs) bool {
	if profileID == "" || outputID == "" {
		return false
	}
	all, err := reader.TenantList(owner, "outputs")
	if err != nil {
		return false
	}
	count := 0
	matched := false
	for _, raw := range all {
		var o Output
		if json.Unmarshal(raw, &o) != nil {
			continue
		}
		if o.ProfileID == profileID {
			count++
			if o.ID == outputID {
				matched = true
			}
		}
	}
	return matched && count == 1
}

// flattenLegacyMultiOutputProfiles splits any legacy 1-Profile-to-N-Outputs
// hierarchy into independent 1:1 Profile+Output pairs on startup so every
// subscription is a standalone flat item while preserving 100% of existing
// Output IDs, feed tokens, token_index entries, device registrations, and
// historical usage attribution.
func (h *server) flattenLegacyMultiOutputProfiles() {
	if h.s == nil {
		return
	}
	owners := map[string]bool{"admin": true}
	if accs, err := h.s.List("accounts"); err == nil {
		for _, raw := range accs {
			var acc store.Account
			if json.Unmarshal(raw, &acc) == nil && acc.ID != "" {
				owners[acc.ID] = true
			}
		}
	}
	ownerList := make([]string, 0, len(owners))
	for ow := range owners {
		ownerList = append(ownerList, ow)
	}
	sort.Strings(ownerList)

	for _, owner := range ownerList {
		rawOutputs, err := h.s.TenantList(owner, "outputs")
		if err != nil || len(rawOutputs) <= 1 {
			continue
		}
		byProfile := map[string][]Output{}
		for _, raw := range rawOutputs {
			var out Output
			if json.Unmarshal(raw, &out) == nil && out.ProfileID != "" {
				byProfile[out.ProfileID] = append(byProfile[out.ProfileID], out)
			}
		}
		for profID, outs := range byProfile {
			if len(outs) <= 1 {
				continue
			}
			var baseProf Profile
			if err := h.s.TenantGet(owner, "profiles", profID, &baseProf); err != nil {
				continue
			}
			sort.Slice(outs, func(i, j int) bool { return outs[i].ID < outs[j].ID })
			// Keep outs[0] bound to baseProf (syncing baseProf.Mode if needed);
			// clone dedicated 1:1 Profile records for outs[1..].
			for idx := 1; idx < len(outs); idx++ {
				sec := outs[idx]
				clonedID := "prof-" + strings.ReplaceAll(sec.ID, "_", "-")
				var existing Profile
				if h.s.TenantGet(owner, "profiles", clonedID, &existing) == nil {
					clonedID = clonedID + "-1"
				}
				var cloned Profile
				rawProf, _ := json.Marshal(baseProf)
				_ = json.Unmarshal(rawProf, &cloned)
				cloned.ID = clonedID
				cloned.IR.ID = clonedID
				if strings.TrimSpace(sec.Name) != "" {
					cloned.Name = sec.Name
					cloned.IR.Name = sec.Name
				}
				if sec.Target.AdapterID != "" {
					cloned.Target = sec.Target
				}
				if sec.Mode != "" {
					cloned.Mode = sec.Mode
				}
				cloned.UpdatedAt = time.Now().UTC()
				if err := h.s.TenantPut(owner, "profiles", cloned.ID, cloned); err != nil {
					log.Printf("flatten subscription clone profile %s/%s failed: %v", owner, cloned.ID, err)
					continue
				}
				sec.ProfileID = cloned.ID
				if err := h.s.TenantPut(owner, "outputs", sec.ID, sec); err != nil {
					log.Printf("flatten subscription relink output %s/%s failed: %v", owner, sec.ID, err)
					continue
				}
				log.Printf("flattened multi-output subscription %s/%s -> dedicated profile %s", owner, sec.ID, cloned.ID)
			}
		}
	}
}
