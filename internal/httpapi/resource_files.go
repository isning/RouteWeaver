package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/domain"
	"routeweaver/internal/resources"
	"routeweaver/internal/store"
)

// Resource intent/provenance is private metadata. File delivery is separately
// authorized by resolving this owner's immutable accepted version and its bytes.
type ownedRuleResource struct {
	domain.RuleResource
	SourceURL             string    `json:"sourceUrl,omitempty"`
	SourceIntervalSeconds int       `json:"sourceIntervalSeconds,omitempty"`
	AcceptedAt            time.Time `json:"acceptedAt,omitempty"`
	Inspection            string    `json:"inspection,omitempty"`
	RefreshStatus         string    `json:"refreshStatus,omitempty"`
	LastRefreshError      string    `json:"lastRefreshError,omitempty"`
}

func (h *server) importRuleResource(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Resource      domain.RuleResource `json:"resource"`
		ContentBase64 *string             `json:"contentBase64,omitempty"`
		Fetch         bool                `json:"fetch,omitempty"`
	}
	if !decode(w, r, &in) {
		return
	}
	owner := current(r).Account.ID
	if err := ensureID(&in.Resource.ID); err != nil {
		storeError(w, err)
		return
	}
	if err := sameOwner(&in.Resource.OwnerID, owner); err != nil {
		fail(w, 403, err.Error())
		return
	}
	if (in.ContentBase64 == nil) == !in.Fetch {
		fail(w, 400, "supply exactly one uploaded file or an explicit fetch")
		return
	}
	if len(in.Resource.Formats) != 1 {
		fail(w, 400, "import requires exactly one rule format entry")
		return
	}
	reqFmt := in.Resource.Formats[0]
	if reqFmt.Path != "" || reqFmt.AcceptedVersion != "" || reqFmt.SizeBytes != 0 {
		fail(w, 400, "delivery paths and accepted versions are assigned by the server")
		return
	}
	var previous json.RawMessage
	if err := h.s.TenantGet(owner, "resources", in.Resource.ID, &previous); err != nil && !errors.Is(err, store.ErrNotFound) {
		storeError(w, err)
		return
	}
	// An explicitly supplied precondition must name this owner's complete opened
	// record. Reject it before any fetch; the same snapshot is fenced at commit.
	_ = r.Header["If-Match"]
	var body []byte
	var sourceURL string
	sourceInterval := 0
	if in.Fetch {
		sourceURL = reqFmt.URL
		sourceInterval = in.Resource.IntervalSeconds
		fetched, err := resources.New(resources.Options{MaxBytes: resources.MaxRuleFileBytes, Timeout: 15 * time.Second}).Fetch(r.Context(), sourceURL)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		body = fetched.Body
	} else {
		if reqFmt.URL != "" {
			fail(w, 400, "an uploaded file cannot claim a remote source URL")
			return
		}
		if len(*in.ContentBase64) > base64.StdEncoding.EncodedLen(resources.MaxRuleFileBytes) {
			fail(w, 413, "uploaded rule file exceeds size limit")
			return
		}
		var err error
		body, err = base64.StdEncoding.Strict().DecodeString(*in.ContentBase64)
		if err != nil {
			fail(w, 400, "invalid base64 file")
			return
		}
	}
	file, err := resources.AcceptRuleFile(in.Resource, body)
	if err != nil {
		fail(w, 422, err.Error())
		return
	}
	record := ownedRuleResource{RuleResource: file.Resource, SourceURL: sourceURL, SourceIntervalSeconds: sourceInterval, AcceptedAt: time.Now().UTC(), Inspection: file.Inspection, RefreshStatus: "accepted"}
	if err = h.putAcceptedResource(owner, previous, record, file); err != nil {
		ruleResourceSaveError(w, err)
		return
	}
	writeJSON(w, 201, h.acceptedResourceView(owner, record))
}

func ruleResourceSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{
			"code":    "RULE_RESOURCE_CHANGED",
			"message": "规则文件已变化，当前输入和所选文件未保存。请保留当前输入，或放弃修改后重新打开最新版本。",
		})
		return
	}
	storeError(w, err)
}

func (h *server) acceptedResourceView(owner string, record ownedRuleResource) json.RawMessage {
	raw, _ := json.Marshal(record)
	return h.tenantRecordView(owner, "resources", raw, false)
}

func resourceMetadata(v ownedRuleResource) any {
	canRefresh := v.SourceURL != ""
	v.SourceURL = ""
	return struct {
		ownedRuleResource
		NativeChecked bool `json:"nativeChecked"`
		CanRefresh    bool `json:"canRefresh"`
	}{v, false, canRefresh}
}

func (h *server) putAcceptedResource(owner string, previous json.RawMessage, record ownedRuleResource, file resources.RuleFile) error {
	var expected any
	if len(previous) > 0 {
		expected = previous
	}
	kind := store.TenantKind(owner, "resources")
	versionKind := store.TenantKind(owner, "resource-versions")
	compares := []store.RecordCompare{{Kind: kind, ID: record.ID, Expected: expected}}
	writes := []store.RecordWrite{{Kind: kind, ID: record.ID, Value: record}}
	fileVer := file.Resource.PrimaryFormat().AcceptedVersion
	var old resources.RuleFile
	err := h.s.TenantGet(owner, "resource-versions", fileVer, &old)
	if errors.Is(err, store.ErrNotFound) {
		compares = append(compares, store.RecordCompare{Kind: versionKind, ID: fileVer, Expected: nil})
		writes = append(writes, store.RecordWrite{Kind: versionKind, ID: fileVer, Value: file})
	} else if err != nil {
		return err
	} else {
		if err = resources.VerifyRuleFile(old); err != nil {
			return err
		}
		if old.Resource.OwnerID != owner || old.Resource.ID != record.ID || old.Resource.PrimaryFormat().AcceptedVersion != fileVer {
			return fmt.Errorf("accepted resource version mismatch")
		}
		compares = append(compares, store.RecordCompare{Kind: versionKind, ID: fileVer, Expected: old})
	}
	return h.s.CompareAndPutRecords(compares, writes)
}

// Refresh is an explicit network mutation. Failure never replaces accepted bytes
// or silently updates a pin; new publication is blocked pending a successful
// refresh or explicit replacement. Previously frozen bundles remain unchanged.
func (h *server) refreshRuleResource(w http.ResponseWriter, r *http.Request) {
	owner := current(r).Account.ID
	var previous json.RawMessage
	if err := h.s.TenantGet(owner, "resources", chi.URLParam(r, "id"), &previous); err != nil {
		storeError(w, err)
		return
	}
	var record ownedRuleResource
	if err := json.Unmarshal(previous, &record); err != nil {
		fail(w, 500, "cannot read resource")
		return
	}
	if record.SourceURL == "" || !record.HasAcceptedVersion() {
		fail(w, 409, "resource has no accepted remote source; import a file or URL explicitly")
		return
	}
	candidate := record.RuleResource
	candidate.Formats = append([]domain.RuleResourceFormat(nil), record.RuleResource.Formats...)
	if candidate.UpdatePolicy == "follow" && len(candidate.Formats) > 0 {
		candidate.Formats[0].Digest = ""
	}
	file, err := resources.New(resources.Options{MaxBytes: resources.MaxRuleFileBytes, Timeout: 15 * time.Second}).FetchRuleFile(r.Context(), record.SourceURL, candidate)
	if err != nil {
		record.RefreshStatus = "failed"
		record.LastRefreshError = err.Error()
		kind := store.TenantKind(owner, "resources")
		saveErr := h.s.CompareAndPutRecords(
			[]store.RecordCompare{{Kind: kind, ID: record.ID, Expected: previous}},
			[]store.RecordWrite{{Kind: kind, ID: record.ID, Value: record}},
		)
		if saveErr != nil {
			ruleResourceSaveError(w, saveErr)
			return
		}
		fail(w, 422, err.Error())
		return
	}
	record.RuleResource = file.Resource
	record.AcceptedAt = time.Now().UTC()
	record.RefreshStatus = "accepted"
	record.LastRefreshError = ""
	record.Inspection = file.Inspection
	if err = h.putAcceptedResource(owner, previous, record, file); err != nil {
		ruleResourceSaveError(w, err)
		return
	}
	writeJSON(w, 200, h.acceptedResourceView(owner, record))
}

func resolveAcceptedRuleFile(owner string, r domain.RuleResource, reader tenantRecordReader) (resources.RuleFile, error) {
	var file resources.RuleFile
	rf := r.PrimaryFormat()
	if rf.AcceptedVersion == "" || reader.TenantGet(owner, "resource-versions", rf.AcceptedVersion, &file) != nil {
		return file, fmt.Errorf("rule file has no accepted owned version; import the file before publishing")
	}
	ff := file.Resource.PrimaryFormat()
	if file.Resource.OwnerID != owner || file.Resource.ID != r.ID || ff.AcceptedVersion != rf.AcceptedVersion || ff.Digest != rf.Digest || ff.Format != rf.Format || ff.FormatVersion != rf.FormatVersion || ff.Behavior != rf.Behavior || ff.Path != rf.Path || ff.SizeBytes != rf.SizeBytes {
		return file, fmt.Errorf("rule file version does not match its owned manifest")
	}
	if err := resources.VerifyRuleFile(file); err != nil {
		return file, err
	}
	return file, nil
}

func (h *server) resolveOwnedResource(owner string, ref domain.RuleResource, reader tenantRecordReader) (domain.RuleResource, error) {
	var current ownedRuleResource
	if err := reader.TenantGet(owner, "resources", ref.ID, &current); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			var shared domain.RuleResource
			if sharedErr := h.s.Get(sharedResourceKind, ref.ID, &shared); sharedErr == nil {
				resolved := shared
				resolved.OwnerID = owner
				resolved.Visibility = "public"
				resolved.DownloadVia = ref.DownloadVia
				resolved.DownloadHTTP = ref.DownloadHTTP
				return resolved, nil
			}
		}
		return ref, fmt.Errorf("rule resource is missing or not owned; save the resource before referencing it")
	}
	if current.OwnerID != owner {
		return ref, fmt.Errorf("rule resource owner mismatch")
	}
	if current.RefreshStatus == "failed" {
		return ref, fmt.Errorf("rule resource refresh failed; refresh or replace it before publishing")
	}
	// A profile's explicitly pinned accepted version is independent of a later
	// replacement of the resource head. Follow selects the current accepted head.
	refVer := ref.PrimaryFormat().AcceptedVersion
	if refVer != "" && ref.UpdatePolicy == "pinned" {
		var file resources.RuleFile
		if reader.TenantGet(owner, "resource-versions", refVer, &file) != nil || file.Resource.OwnerID != owner || file.Resource.ID != ref.ID {
			return ref, fmt.Errorf("pinned rule resource version is missing or not owned")
		}
		if err := resources.VerifyRuleFile(file); err != nil {
			return ref, err
		}
		pinned := file.Resource
		pinned.UpdatePolicy = "pinned"
		pinned.DownloadVia = ref.DownloadVia
		pinned.DownloadHTTP = ref.DownloadHTTP
		return pinned, nil
	}
	resolved := current.RuleResource
	// Download routing belongs to this profile reference, not the shared
	// resource manifest, so it must survive resolving the owned file metadata.
	resolved.DownloadVia = ref.DownloadVia
	resolved.DownloadHTTP = ref.DownloadHTTP
	if resolved.HasAcceptedVersion() {
		for _, f := range resolved.Formats {
			if f.AcceptedVersion == "" && f.Location != "local" {
				continue
			}
			single := resolved
			single.Formats = []domain.RuleResourceFormat{f}
			if _, err := resolveAcceptedRuleFile(owner, single, reader); err != nil {
				return ref, err
			}
		}
	} else if resolved.HasLocation("local") || resolved.Visibility != "public" || resolved.UpdatePolicy == "pinned" {
		return ref, fmt.Errorf("private and local rule files must be imported before use")
	}
	return resolved, nil
}

// inlineXrayRuleFiles resolves immutable, owned rule data for the compiler.
// The saved profile keeps the original references and update policies.
func inlineXrayRuleFiles(owner string, ir domain.ClientProfileIR, reader tenantRecordReader) (domain.ClientProfileIR, error) {
	if len(ir.Resources) == 0 {
		return ir, nil
	}
	if len(ir.Resources) > resources.MaxBundleFiles {
		return ir, fmt.Errorf("too many rule files; maximum %d", resources.MaxBundleFiles)
	}
	matches := make(map[string]domain.MatchExpression, len(ir.Resources))
	size := int64(0)
	for _, ref := range ir.Resources {
		selected := ref
		if candidate, ok := ref.ResolveForFormats([]string{"mihomo-yaml", "mihomo-text", "surge-list", "sing-box-source"}); ok {
			selected = candidate
		}
		refFmt := selected.PrimaryFormat()
		size += refFmt.SizeBytes
		if size > resources.MaxBundleFileBytes {
			return ir, fmt.Errorf("rule files exceed accepted size limit")
		}
		file, err := resolveAcceptedRuleFile(owner, selected, reader)
		if err != nil {
			return ir, fmt.Errorf("XRAY_RULE_FILE_UNSUPPORTED: %s: %w", ref.ID, err)
		}
		project := resources.MihomoRuleMatch
		if refFmt.Format == "sing-box-source" {
			project = resources.SingBoxSourceRuleMatch
		}
		match, err := project(file)
		if err != nil {
			return ir, fmt.Errorf("XRAY_RULE_FILE_UNSUPPORTED: %s: %w", ref.ID, err)
		}
		matches[ref.ID] = match
	}
	var expand func(match domain.MatchExpression) domain.MatchExpression
	expand = func(match domain.MatchExpression) domain.MatchExpression {
		if match.Op == "resource" {
			if resolved, ok := matches[match.Value]; ok {
				return resolved
			}
		}
		if len(match.Children) != 0 {
			children := make([]domain.MatchExpression, len(match.Children))
			for i, child := range match.Children {
				children[i] = expand(child)
			}
			match.Children = children
		}
		return match
	}
	rules := make([]domain.PolicyRule, len(ir.Rules))
	for i, rule := range ir.Rules {
		rule.Match = expand(rule.Match)
		rules[i] = rule
	}
	ir.Rules = rules
	ir.Resources = nil
	return ir, nil
}
