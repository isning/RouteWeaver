package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

// Preview errors may include a repair location for one narrowly typed domain
// failure. The legacy status and detail remain unchanged for every caller.
func failProfileValidation(w http.ResponseWriter, status int, err error) {
	var missing *domain.MissingActionReferenceError
	if !errors.As(err, &missing) {
		fail(w, status, err.Error())
		return
	}
	location := map[string]string{"kind": missing.Location.Kind}
	if missing.Location.ID != "" {
		location["id"] = missing.Location.ID
	}
	writeJSON(w, status, map[string]any{
		"detail": err.Error(),
		"validation": map[string]any{
			"code":      "missing_action_reference",
			"reference": map[string]string{"kind": missing.Reference.Kind, "id": missing.Reference.Ref},
			"location":  location,
		},
	})
}

// preparedOutput is shared by existing-output review and publication. All
// tenant inputs are captured once and the digest covers unredacted final bytes.
// Random publication revision/time are assigned only after review verification.
type preparedOutput struct {
	output Output
	result render.ClientResult
	digest string
}

func isSyntheticRuntimeIdentity(id string) bool {
	return id == domain.RuntimeTailscaleNodeID || id == domain.RuntimeTailscaleGroupID
}

func mapsHaveSameStringKeys(a, b map[string]string) bool {
	for k := range a {
		if isSyntheticRuntimeIdentity(k) {
			continue
		}
		if _, ok := b[k]; !ok {
			return false
		}
	}
	for k := range b {
		if isSyntheticRuntimeIdentity(k) {
			continue
		}
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

func (h *server) prepareOutput(owner string, output Output, inputs *templateInputs) (preparedOutput, error) {
	return h.prepareOutputWithAttributionOpts(owner, output, inputs, nil, output.Attribution != nil && inputs.platform == nil, inputs.platform == nil)
}

func (h *server) prepareOutputWithAttribution(owner string, output Output, inputs *templateInputs, overlay map[string]PublicEntryGrant, bestEffortUnapplied bool) (preparedOutput, error) {
	return h.prepareOutputWithAttributionOpts(owner, output, inputs, overlay, bestEffortUnapplied, false)
}

func (h *server) prepareOutputWithAttributionOpts(owner string, output Output, inputs *templateInputs, overlay map[string]PublicEntryGrant, bestEffortUnapplied bool, allowParentRotationPreview bool) (preparedOutput, error) {
	var candidate preparedOutput
	if output.Name == "" {
		return candidate, fmt.Errorf("subscription name required")
	}
	var p Profile
	if err := inputs.TenantGet(owner, "profiles", output.ProfileID, &p); err != nil {
		return candidate, fmt.Errorf("profile missing or not owned")
	}
	var reader tenantRecordReader = inputs
	if output.Attribution != nil {
		reader = attributedOutputReader{
			server:                     h,
			inputs:                     inputs,
			owner:                      owner,
			outputID:                   output.ID,
			attribution:                output.Attribution,
			overlay:                    overlay,
			bestEffortUnapplied:        bestEffortUnapplied,
			allowParentRotationPreview: allowParentRotationPreview,
		}
	}
	if err := h.materializeProfileWithReader(owner, &p, reader); err != nil {
		return candidate, err
	}
	boundedRender := inputs.platform != nil || (inputs.readBudget != nil && p.IR.HasAnyNativeOverride())
	if !boundedRender {
		if err := domain.ValidateClientProfile(p.IR); err != nil {
			return candidate, err
		}
	}
	if output.Target.AdapterID == "" {
		output.Target = p.Target
	}
	if output.Target.AdapterID == "" {
		output.Target = h.defaultTargetForProfile(p)
	}
	if output.Mode == "" {
		output.Mode = p.Mode
	}
	p.IR.NameAllocations = output.NameAllocations
	renderIR := p.IR
	if output.Target.AdapterID == "xray" && output.Mode == render.FullConfig {
		if boundedRender && len(renderIR.Resources) != 0 {
			// The dashboard has already bounded resource reads and parsing.
			// Validate the source tree before recursively replacing its leaves.
			if err := domain.ValidateClientProfile(renderIR); err != nil {
				return candidate, err
			}
		}
		var err error
		renderIR, err = inlineXrayRuleFiles(owner, renderIR, inputs)
		if err != nil {
			return candidate, err
		}
	}
	var result render.ClientResult
	var err error
	if boundedRender {
		// Only the read-only dashboard opts into this contract. It checks the
		// materialized IR before recursive validation and bounds every rendering
		// phase; a declined candidate remains explicitly unchecked.
		result, err = render.DefaultClients().RenderBounded(renderIR, output.Target, output.Mode)
	} else {
		result, err = render.DefaultClients().Render(renderIR, output.Target, output.Mode)
	}
	if err != nil {
		return candidate, err
	}
	files, err := freezeOutputRuleFilesForTarget(owner, result.Resources, output.Target, inputs)
	if err != nil {
		return candidate, err
	}
	output.ResourceFiles = files
	if len(result.Artifacts) != 1 {
		return candidate, fmt.Errorf("subscription requires one deliverable configuration")
	}
	output.PlatformDependencies = []EntryDependency{}
	for _, endpoint := range p.IR.Endpoints {
		if endpoint.Origin != "platform-entry" {
			continue
		}
		if len(endpoint.Provenance) != 1 {
			return candidate, fmt.Errorf("platform entry provenance missing")
		}
		ref := endpoint.Provenance[0]
		dependencyID := endpoint.ID
		if output.Attribution != nil {
			if isolated, ok := output.Attribution.Grants[endpoint.ID]; ok && isolated != "" {
				dependencyID = isolated
			}
		}
		output.PlatformDependencies = append(output.PlatformDependencies, EntryDependency{ID: dependencyID, RouteID: ref.SourceID, CredentialVersion: ref.SnapshotID, ConnectionDigest: connectionDigest(endpoint.Connection)})
	}
	output.NameAllocations = result.NameAllocations
	output.Artifacts = result.Artifacts
	output.MihomoAlternative = ""
	output.SingBoxAlternative = ""
	output.SurgeAlternative = ""
	output.LoonAlternative = ""
	output.QuanXAlternative = ""
	output.ShadowrocketAlternative = ""
	if p.IR.NativeOverride == nil && len(files) == 0 {
		alternate := p.IR
		alternate.NameAllocations = result.NameAllocations
		clients := render.DefaultClients()
		for _, candidate := range []struct {
			target  render.Target
			content *string
		}{
			{render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, &output.MihomoAlternative},
			{render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, &output.SingBoxAlternative},
			{render.Target{AdapterID: "surge", Version: render.SurgeVersion}, &output.SurgeAlternative},
			{render.Target{AdapterID: "loon", Version: render.LoonVersion}, &output.LoonAlternative},
			{render.Target{AdapterID: "quanx", Version: render.QuanXVersion}, &output.QuanXAlternative},
			{render.Target{AdapterID: "shadowrocket", Version: render.ShadowrocketVersion}, &output.ShadowrocketAlternative},
		} {
			if candidate.target.AdapterID == output.Target.AdapterID {
				continue
			}
			var compiled render.ClientResult
			var cErr error
			if boundedRender {
				compiled, cErr = clients.RenderBounded(alternate, candidate.target, output.Mode)
			} else {
				compiled, cErr = clients.Render(alternate, candidate.target, output.Mode)
			}
			if cErr == nil && len(compiled.Artifacts) == 1 &&
				mapsHaveSameStringKeys(compiled.Names, result.Names) &&
				len(compiled.Artifacts[0].Content) <= 1<<20 {
				if candFiles, fErr := freezeOutputRuleFilesForTarget(owner, compiled.Resources, candidate.target, inputs); fErr == nil && len(candFiles) == 0 {
					*candidate.content = compiled.Artifacts[0].Content
				}
			}
		}
	}
	output.ShareLinks = ""
	output.ShadowrocketShareLinks = ""
	output.XrayNodeConfigs = ""
	output.XrayFullConfig = ""
	if output.Mode == render.NodesOnly {
		output.ShareLinks = render.ClientShareLinks(p.IR, result.Names)
		output.ShadowrocketShareLinks = render.ShadowrocketShareLinks(p.IR, result.Names)
		if output.Target.AdapterID == "xray" {
			output.XrayNodeConfigs = result.Artifacts[0].Content
		} else {
			output.XrayNodeConfigs = render.XrayNodeConfigs(p.IR, result.Names)
		}
	} else if output.Target.AdapterID == "xray" {
		output.XrayFullConfig = result.Artifacts[0].Content
	} else if p.IR.NativeOverride == nil {
		alternate := p.IR
		alternate.NameAllocations = result.NameAllocations
		if compiled, err := render.DefaultClients().RenderBounded(alternate, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, output.Mode); err == nil && len(compiled.Artifacts) == 1 && len(compiled.Resources) == 0 && mapsHaveSameStringKeys(compiled.Names, result.Names) && len(compiled.Artifacts[0].Content) <= 1<<20 {
			output.XrayFullConfig = compiled.Artifacts[0].Content
		}
	}
	output.SemanticSnapshot = result.Semantics
	output.RoutingSummary = summarizeOutputRouting(p, output.Mode, result.Names)
	output.RoutingIntent = summarizeFrozenRoutingIntent(p.IR, output.Mode, result.Names, maxFrozenRoutingIntentBytes)
	encodedOutput, err := json.Marshal(output)
	if err == nil && len(encodedOutput) > 24<<20 && (output.MihomoAlternative != "" || output.SingBoxAlternative != "") {
		output.MihomoAlternative = ""
		output.SingBoxAlternative = ""
		encodedOutput, err = json.Marshal(output)
	}
	if err == nil && len(encodedOutput) > 24<<20 && output.hasXrayConfig() {
		output.XrayNodeConfigs = ""
		output.XrayFullConfig = ""
		encodedOutput, err = json.Marshal(output)
	}
	if err == nil && len(encodedOutput) > 24<<20 && output.ShareLinks != "" {
		output.ShareLinks = ""
		output.ShadowrocketShareLinks = ""
		encodedOutput, err = json.Marshal(output)
	}
	if err == nil && len(encodedOutput) > 24<<20 && output.SemanticSnapshot != nil {
		// Optional comparison metadata must not reduce accepted publication size.
		output.SemanticSnapshot = nil
		encodedOutput, err = json.Marshal(output)
	}
	if err == nil && len(encodedOutput) > 24<<20 && output.RoutingIntent != nil {
		// Detail enrichment must not lower the existing publication capacity.
		// Keep an explicitly partial ordered snapshot when it fits; otherwise
		// retain unavailable detail rather than inventing or truncating policy.
		encodedIntent, _ := json.Marshal(output.RoutingIntent)
		budget := len(encodedIntent) - (len(encodedOutput) - (24 << 20))
		output.RoutingIntent = summarizeFrozenRoutingIntent(p.IR, output.Mode, result.Names, budget)
		encodedOutput, err = json.Marshal(output)
	}
	if err != nil || len(encodedOutput) > 24<<20 {
		return candidate, fmt.Errorf("output exceeds accepted record size limit")
	}
	// Version and owner prevent cross-purpose and cross-tenant digest reuse. The
	// exact captured output also binds retained names, revision and token state.
	raw, err := json.Marshal(struct {
		Scope  string
		Owner  string
		Inputs []store.RecordCompare
		Sets   []store.RecordSetCompare
		Output Output
		Result render.ClientResult
	}{"routeweaver/output-review/v1", owner, inputs.compares(), inputs.sets, output, result})
	if err != nil {
		return candidate, err
	}
	digest := sha256.Sum256(raw)
	return preparedOutput{output: output, result: result, digest: hex.EncodeToString(digest[:])}, nil
}

// publicationEffect describes the exact issuance decision of the captured output.
// It reveals no token or URL; the existing review digest binds that token state.
type outputPublicationEffect struct {
	Version int    `json:"version"`
	Link    string `json:"link"`
}

func (p preparedOutput) publicationEffect() *outputPublicationEffect {
	link := "preserve"
	if p.output.Token == "" {
		link = "replace"
	}
	return &outputPublicationEffect{Version: 1, Link: link}
}

type outputRoutingReview struct {
	SemanticChanges      *outputSemanticChanges
	NodeChanges          *outputNodeChanges
	PlatformEntryRefresh *outputPlatformEntryRefresh
	PublicationEffect    *outputPublicationEffect
	Candidate            *RoutingSummary
	Published            *RoutingSummary
	CandidateIntent      *FrozenRoutingIntent
	PublishedIntent      *FrozenRoutingIntent
}

func writeProfilePreview(w http.ResponseWriter, result render.ClientResult, outputID, scope, digest string, routing *outputRoutingReview) {
	// Redaction is presentation-only, after the exact final artifact digest.
	artifacts := append([]domain.Artifact(nil), result.Artifacts...)
	for i := range artifacts {
		artifacts[i].Content = redactArtifact(artifacts[i].Content)
	}
	resourceMetadata := append([]domain.RuleResource(nil), result.Resources...)
	for i := range resourceMetadata {
		resourceMetadata[i] = redactRuleResource(resourceMetadata[i])
	}
	response := map[string]any{"outputId": outputID, "previewScope": scope, "valid": true, "nativeChecked": false, "artifacts": artifacts, "resources": resourceMetadata, "names": result.Names, "nativeOverride": result.NativeOverride, "diagnostics": []string{}}
	if routing != nil {
		if routing.Candidate != nil {
			response["routingSummary"] = routing.Candidate
		}
		if routing.CandidateIntent != nil {
			response["routingIntent"] = routing.CandidateIntent
		}
		if scope == "output-update" {
			if routing.SemanticChanges != nil {
				response["semanticChanges"] = routing.SemanticChanges
			}
			if routing.NodeChanges != nil {
				response["nodeChanges"] = routing.NodeChanges
			}
			if routing.PlatformEntryRefresh != nil {
				response["platformEntryRefresh"] = routing.PlatformEntryRefresh
			}
			if routing.PublicationEffect != nil {
				response["publicationEffect"] = routing.PublicationEffect
			}
			response["publishedRoutingSummary"] = routing.Published
			if routing.PublishedIntent != nil {
				response["publishedRoutingIntent"] = routing.PublishedIntent
			}
		}
	}
	if digest != "" {
		response["previewDigest"] = digest
	}
	writeJSON(w, 200, response)
}

// outputCreationRequest describes a new output, not an existing output review.
// The optional digest keeps legacy callers' current-input semantics explicit.
type outputCreationRequest struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	ProfileID     string            `json:"profileId"`
	Target        render.Target     `json:"target"`
	Mode          render.OutputMode `json:"mode"`
	PreviewDigest *string           `json:"previewDigest,omitempty"`
}

func (in outputCreationRequest) output() Output {
	return Output{ID: in.ID, Name: in.Name, ProfileID: in.ProfileID, Target: in.Target, Mode: in.Mode}
}

func (h *server) previewNewOutput(w http.ResponseWriter, r *http.Request) {
	var in outputCreationRequest
	if !decode(w, r, &in) {
		return
	}
	if in.ID == "" || !domain.ValidID(in.ID) {
		fail(w, 422, "new output preview requires a stable output id")
		return
	}
	owner := current(r).Account.ID
	var old Output
	if err := h.s.TenantGet(owner, "outputs", in.ID, &old); err == nil {
		fail(w, 409, "output id already exists")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		storeError(w, err)
		return
	}
	prepared, err := h.prepareOutput(owner, in.output(), newTemplateInputs(h.s))
	if err != nil {
		failProfileValidation(w, 422, err)
		return
	}
	writeProfilePreview(w, prepared.result, in.ID, "new-output", prepared.digest, &outputRoutingReview{Candidate: prepared.output.RoutingSummary, CandidateIntent: prepared.output.RoutingIntent})
}

func liveAllocatedNames(ir domain.ClientProfileIR) (map[string]string, error) {
	ir = domain.ExpandStickyGroups(ir)
	items := make([]domain.NamedIdentity, 0, len(ir.Endpoints)+len(ir.Groups))
	for _, ep := range ir.Endpoints {
		items = append(items, domain.NamedIdentity{ID: ep.ID, Name: ep.Name})
	}
	for _, g := range ir.Groups {
		items = append(items, domain.NamedIdentity{ID: g.ID, Name: g.Name})
	}
	allocs, err := domain.AllocateNames(items, ir.NameAllocations)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(allocs))
	for id, alloc := range allocs {
		names[id] = alloc.OutputName
	}
	return names, nil
}

// renderFeedLive performs a lightweight live render of a published output for
// a single negotiated feedRepresentation without CAS input recording, alternate
// format compilation, routing summaries, 24MB size trimming, or review digests.
func (h *server) renderFeedLive(owner string, output Output, representation feedRepresentation) (Output, error) {
	if output.Name == "" {
		return output, fmt.Errorf("subscription name required")
	}
	var p Profile
	if err := h.s.TenantGet(owner, "profiles", output.ProfileID, &p); err != nil {
		return output, fmt.Errorf("profile missing or not owned")
	}
	var reader tenantRecordReader = liveFeedReader{h.s}
	if output.Attribution != nil {
		reader = attributedOutputReader{server: h, reader: h.s, owner: owner, outputID: output.ID, attribution: output.Attribution, bestEffortUnapplied: true}
	}
	if err := h.materializeProfileWithReader(owner, &p, reader); err != nil {
		return output, err
	}
	if err := domain.ValidateClientProfile(p.IR); err != nil {
		return output, err
	}
	if output.Target.AdapterID == "" {
		output.Target = p.Target
	}
	if output.Target.AdapterID == "" {
		output.Target = h.defaultTargetForProfile(p)
	}
	if output.Mode == "" {
		output.Mode = p.Mode
	}
	p.IR.NameAllocations = output.NameAllocations
	output.PlatformDependencies = []EntryDependency{}
	for _, endpoint := range p.IR.Endpoints {
		if endpoint.Origin != "platform-entry" {
			continue
		}
		if len(endpoint.Provenance) != 1 {
			return output, fmt.Errorf("platform entry provenance missing")
		}
		ref := endpoint.Provenance[0]
		dependencyID := endpoint.ID
		if output.Attribution != nil {
			if isolated, ok := output.Attribution.Grants[endpoint.ID]; ok && isolated != "" {
				dependencyID = isolated
			}
		}
		output.PlatformDependencies = append(output.PlatformDependencies, EntryDependency{
			ID:                dependencyID,
			RouteID:           ref.SourceID,
			CredentialVersion: ref.SnapshotID,
			ConnectionDigest:  connectionDigest(endpoint.Connection),
		})
	}

	if (representation == feedMihomoAlternative && output.Target.AdapterID == "mihomo") ||
		(representation == feedSingBoxAlternative && output.Target.AdapterID == "sing-box") ||
		(representation == feedXrayConfig && output.Target.AdapterID == "xray") ||
		(representation == feedSurgeAlternative && output.Target.AdapterID == "surge") ||
		(representation == feedLoonAlternative && output.Target.AdapterID == "loon") ||
		(representation == feedQuanXAlternative && output.Target.AdapterID == "quanx") ||
		(representation == feedShadowrocketAlternative && output.Target.AdapterID == "shadowrocket") {
		representation = feedConfiguration
	}

	switch representation {
	case feedMetadata:
		renderIR := p.IR
		if output.Target.AdapterID == "xray" && output.Mode == render.FullConfig {
			var err error
			renderIR, err = inlineXrayRuleFiles(owner, renderIR, reader)
			if err != nil {
				return output, err
			}
		}
		primary, err := render.DefaultClients().Render(renderIR, output.Target, output.Mode)
		if err != nil {
			return output, err
		}
		files, err := freezeOutputRuleFilesForTarget(owner, primary.Resources, output.Target, reader)
		if err != nil {
			return output, err
		}
		output.ResourceFiles = files
		output.NameAllocations = primary.NameAllocations
		output.Artifacts = primary.Artifacts
		output.MihomoAlternative = ""
		output.SingBoxAlternative = ""
		output.SurgeAlternative = ""
		output.LoonAlternative = ""
		output.QuanXAlternative = ""
		output.ShadowrocketAlternative = ""
		output.ShareLinks = ""
		output.ShadowrocketShareLinks = ""
		output.XrayNodeConfigs = ""
		output.XrayFullConfig = ""
		if len(files) == 0 && p.IR.NativeOverride == nil {
			alternate := p.IR
			alternate.NameAllocations = primary.NameAllocations
			clients := render.DefaultClients()
			for _, cand := range []struct {
				target  render.Target
				content *string
			}{
				{render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, &output.MihomoAlternative},
				{render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, &output.SingBoxAlternative},
				{render.Target{AdapterID: "surge", Version: render.SurgeVersion}, &output.SurgeAlternative},
				{render.Target{AdapterID: "loon", Version: render.LoonVersion}, &output.LoonAlternative},
				{render.Target{AdapterID: "quanx", Version: render.QuanXVersion}, &output.QuanXAlternative},
				{render.Target{AdapterID: "shadowrocket", Version: render.ShadowrocketVersion}, &output.ShadowrocketAlternative},
			} {
				if cand.target.AdapterID == output.Target.AdapterID {
					continue
				}
				if compiled, cErr := clients.Render(alternate, cand.target, output.Mode); cErr == nil &&
					len(compiled.Artifacts) == 1 &&
					mapsHaveSameStringKeys(compiled.Names, primary.Names) &&
					len(compiled.Artifacts[0].Content) <= 1<<20 {
					if candFiles, fErr := freezeOutputRuleFilesForTarget(owner, compiled.Resources, cand.target, reader); fErr == nil && len(candFiles) == 0 {
						*cand.content = compiled.Artifacts[0].Content
					}
				}
			}
		}
		if output.Mode == render.NodesOnly {
			output.ShareLinks = render.ClientShareLinks(p.IR, primary.Names)
			output.ShadowrocketShareLinks = render.ShadowrocketShareLinks(p.IR, primary.Names)
			if output.Target.AdapterID == "xray" && len(primary.Artifacts) == 1 {
				output.XrayNodeConfigs = primary.Artifacts[0].Content
			} else {
				output.XrayNodeConfigs = render.XrayNodeConfigs(p.IR, primary.Names)
			}
		} else if output.Target.AdapterID == "xray" && len(primary.Artifacts) == 1 {
			output.XrayFullConfig = primary.Artifacts[0].Content
		} else if p.IR.NativeOverride == nil && len(files) == 0 {
			alternate := p.IR
			alternate.NameAllocations = primary.NameAllocations
			if compiled, cErr := render.DefaultClients().RenderBounded(alternate, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, output.Mode); cErr == nil &&
				len(compiled.Artifacts) == 1 && len(compiled.Resources) == 0 &&
				mapsHaveSameStringKeys(compiled.Names, primary.Names) &&
				len(compiled.Artifacts[0].Content) <= 1<<20 {
				output.XrayFullConfig = compiled.Artifacts[0].Content
			}
		}
		return output, nil

	case feedMihomoAlternative, feedSingBoxAlternative, feedSurgeAlternative, feedLoonAlternative, feedQuanXAlternative, feedShadowrocketAlternative:
		target := render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
		dest := &output.MihomoAlternative
		switch representation {
		case feedSingBoxAlternative:
			target, dest = render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, &output.SingBoxAlternative
		case feedSurgeAlternative:
			target, dest = render.Target{AdapterID: "surge", Version: render.SurgeVersion}, &output.SurgeAlternative
		case feedLoonAlternative:
			target, dest = render.Target{AdapterID: "loon", Version: render.LoonVersion}, &output.LoonAlternative
		case feedQuanXAlternative:
			target, dest = render.Target{AdapterID: "quanx", Version: render.QuanXVersion}, &output.QuanXAlternative
		case feedShadowrocketAlternative:
			target, dest = render.Target{AdapterID: "shadowrocket", Version: render.ShadowrocketVersion}, &output.ShadowrocketAlternative
		}
		if p.IR.NativeOverride != nil {
			*dest = ""
			return output, nil
		}
		renderIR := p.IR
		if output.Target.AdapterID == "xray" && output.Mode == render.FullConfig {
			var xErr error
			renderIR, xErr = inlineXrayRuleFiles(owner, renderIR, reader)
			if xErr != nil {
				*dest = ""
				return output, nil
			}
		}
		primary, pErr := render.DefaultClients().Render(renderIR, output.Target, output.Mode)
		compiled, err := render.DefaultClients().Render(p.IR, target, output.Mode)
		if err != nil || pErr != nil || !mapsHaveSameStringKeys(compiled.Names, primary.Names) {
			*dest = ""
			return output, nil
		}
		files, err := freezeOutputRuleFilesForTarget(owner, compiled.Resources, target, reader)
		if err != nil {
			return output, err
		}
		output.ResourceFiles = files
		content := ""
		if len(files) == 0 && len(compiled.Artifacts) == 1 && len(compiled.Artifacts[0].Content) <= 1<<20 {
			content = compiled.Artifacts[0].Content
		}
		*dest = content
		return output, nil

	case feedShareLinks, feedBase64Links, feedHappLinks, feedShadowrocketBase64Links:
		files, err := freezeOutputRuleFilesForTarget(owner, p.IR.Resources, output.Target, reader)
		if err != nil {
			return output, err
		}
		output.ResourceFiles = files
		if output.Mode != render.NodesOnly {
			output.ShareLinks = ""
			output.ShadowrocketShareLinks = ""
			return output, nil
		}
		names, err := liveAllocatedNames(p.IR)
		if err != nil {
			return output, err
		}
		output.ShareLinks = render.ClientShareLinks(p.IR, names)
		if representation == feedShadowrocketBase64Links {
			output.ShadowrocketShareLinks = render.ShadowrocketShareLinks(p.IR, names)
		}
		return output, nil

	case feedXrayConfig:
		files, err := freezeOutputRuleFilesForTarget(owner, p.IR.Resources, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, reader)
		if err != nil {
			return output, err
		}
		output.ResourceFiles = files
		if output.Mode == render.NodesOnly {
			names, err := liveAllocatedNames(p.IR)
			if err != nil {
				return output, err
			}
			output.XrayNodeConfigs = render.XrayNodeConfigs(p.IR, names)
		} else {
			output.XrayFullConfig = ""
			if p.IR.NativeOverride == nil {
				primary, pErr := render.DefaultClients().RenderBounded(p.IR, output.Target, output.Mode)
				if compiled, err := render.DefaultClients().RenderBounded(p.IR, render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}, output.Mode); err == nil && pErr == nil && mapsHaveSameStringKeys(compiled.Names, primary.Names) && len(compiled.Artifacts) == 1 && len(compiled.Resources) == 0 && len(compiled.Artifacts[0].Content) <= 1<<20 {
					output.XrayFullConfig = compiled.Artifacts[0].Content
				}
			}
		}
		return output, nil

	default: // feedConfiguration, feedNegotiated
		renderIR := p.IR
		if output.Target.AdapterID == "xray" && output.Mode == render.FullConfig {
			var err error
			renderIR, err = inlineXrayRuleFiles(owner, renderIR, reader)
			if err != nil {
				return output, err
			}
		}
		result, err := render.DefaultClients().Render(renderIR, output.Target, output.Mode)
		if err != nil {
			return output, err
		}
		files, err := freezeOutputRuleFilesForTarget(owner, result.Resources, output.Target, reader)
		if err != nil {
			return output, err
		}
		if len(result.Artifacts) != 1 {
			return output, fmt.Errorf("subscription requires one deliverable configuration")
		}
		output.ResourceFiles = files
		output.NameAllocations = result.NameAllocations
		output.Artifacts = result.Artifacts
		if output.Target.AdapterID == "xray" {
			if output.Mode == render.NodesOnly {
				output.XrayNodeConfigs = result.Artifacts[0].Content
			} else {
				output.XrayFullConfig = result.Artifacts[0].Content
			}
		}
		return output, nil
	}
}
