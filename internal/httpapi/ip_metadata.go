package httpapi

import (
	"net/http"
	"net/netip"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/ipmeta"
)

type ipMetadataItem struct {
	IP string `json:"ip"`
	ipmeta.Result
}
type ipMetadataView struct {
	Available bool             `json:"available"`
	Sources   []ipmeta.Source  `json:"sources"`
	Items     []ipMetadataItem `json:"items"`
	Truncated bool             `json:"truncated"`
}

// Call only with server-derived addresses already authorized for this account.
// Never provides an arbitrary IP lookup endpoint or sends addresses over a network.
func (h *server) ipMetadata(ips []string) ipMetadataView {
	var db *ipmeta.Database
	if h.opts.IPMetadata != nil {
		db = h.opts.IPMetadata.Snapshot()
	}
	out := ipMetadataView{Available: db != nil, Sources: db.Sources(), Items: []ipMetadataItem{}}
	if db == nil {
		return out
	}
	if len(ips) > 100 {
		ips = ips[:100]
		out.Truncated = true
	}
	for _, raw := range ips {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			continue
		}
		out.Items = append(out.Items, ipMetadataItem{IP: ip.Unmap().String(), Result: db.Lookup(ip)})
	}
	return out
}

type ipMetadataStatusView struct {
	Refresh          *ipmeta.UpdateStatus `json:"refresh,omitempty"`
	Available        bool                 `json:"available"`
	Sources          []ipmeta.Source      `json:"sources"`
	RefreshAvailable bool                 `json:"refreshAvailable"`
}

const ipMetadataPath = "/admin/ip-metadata"

type ipMetadataRefreshView struct {
	Status string `json:"status" enum:"queued"`
}

func (h *server) registerIPMetadataAdmin(r chi.Router) {
	r.Get(ipMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		metadata := h.ipMetadata(nil)
		result := ipMetadataStatusView{
			Available: metadata.Available, Sources: metadata.Sources,
			RefreshAvailable: h.opts.RequestIPMetadataRefresh != nil,
		}
		if h.opts.IPMetadataRefreshStatus != nil {
			status := h.opts.IPMetadataRefreshStatus()
			result.Refresh = &status
		}
		writeJSON(w, http.StatusOK, result)
	})
	r.Post(ipMetadataPath+"/refresh", func(w http.ResponseWriter, _ *http.Request) {
		if h.opts.RequestIPMetadataRefresh == nil {
			fail(w, http.StatusConflict, "automatic IP database updates are unavailable")
			return
		}
		h.opts.RequestIPMetadataRefresh()
		writeJSON(w, http.StatusAccepted, ipMetadataRefreshView{Status: "queued"})
	})
}
