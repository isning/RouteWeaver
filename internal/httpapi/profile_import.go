package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

type nativeProfileImportRequest struct {
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name"`
	Content   string            `json:"content"`
	Resources map[string]string `json:"resources,omitempty"` // provider name -> owned resource ID
}

type nativeProfileImportResponse struct {
	Profile      *Profile                    `json:"profile,omitempty"`
	Warnings     []importer.Diagnostic       `json:"warnings"`
	Requirements []nativeResourceRequirement `json:"resourceRequirements,omitempty"`
}

type nativeResourceRequirement struct {
	Name      string                 `json:"name"`
	Type      string                 `json:"type"`
	Behavior  string                 `json:"behavior,omitempty"`
	Format    string                 `json:"format"`
	URL       string                 `json:"url,omitempty"`
	Path      string                 `json:"path,omitempty"`
	Interval  int                    `json:"intervalSeconds,omitempty"`
	Available []nativeResourceOption `json:"available"`
}

type nativeResourceOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// previewNativeProfileImport validates and converts an uploaded client-core
// configuration without persisting it. The caller saves the returned profile
// through the normal profile endpoint after reviewing omitted sections.
func (h *server) previewNativeProfileImport(w http.ResponseWriter, r *http.Request) {
	var request nativeProfileImportRequest
	if !decode(w, r, &request) {
		return
	}
	if request.ID == "" {
		if err := ensureID(&request.ID); err != nil {
			storeError(w, err)
			return
		}
	}
	owner := current(r).Account.ID
	importRequest := importer.ClientProfileImportRequest{
		ProfileID: request.ID, Name: request.Name, OwnerID: owner,
		Revision: "imported", Content: []byte(request.Content),
	}
	adapterID := chi.URLParam(r, "format")
	if adapterID == "sing-box" {
		names, ruleSets, providerErr := importer.SingBoxProfileUsedRuleSets(importRequest.Content)
		if providerErr != nil {
			fail(w, http.StatusUnprocessableEntity, providerErr.Error())
			return
		}
		if len(names) == 0 && len(request.Resources) > 0 {
			fail(w, http.StatusUnprocessableEntity, "此 sing-box 配置没有使用可映射的规则集")
			return
		}
		if len(names) > 0 {
			stored, listErr := h.s.TenantList(owner, "resources")
			if listErr != nil {
				storeError(w, listErr)
				return
			}
			if len(request.Resources) == 0 {
				requirements := make([]nativeResourceRequirement, 0, len(names))
				for _, name := range names {
					provider := ruleSets[name]
					format := "sing-box-source"
					if provider.Format == "binary" {
						format = "srs"
					}
					requirement := nativeResourceRequirement{Name: name, Type: provider.Type, Format: format, URL: provider.URL, Path: provider.Path, Interval: provider.IntervalSeconds, Available: []nativeResourceOption{}}
					for _, raw := range stored {
						var candidate ownedRuleResource
						if json.Unmarshal(raw, &candidate) != nil || candidate.OwnerID != owner || candidate.RefreshStatus == "failed" || !importer.SingBoxRuleSetResourceMatches(provider, candidate.RuleResource) {
							continue
						}
						if candidate.HasLocation("local") {
							if _, err := resolveAcceptedRuleFile(owner, candidate.RuleResource, h.s); err != nil {
								continue
							}
						}
						label := candidate.Name
						if label == "" {
							label = candidate.ID
						}
						requirement.Available = append(requirement.Available, nativeResourceOption{ID: candidate.ID, Name: label})
					}
					requirements = append(requirements, requirement)
				}
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, http.StatusOK, nativeProfileImportResponse{Requirements: requirements})
				return
			}
			used := make(map[string]bool, len(names))
			for _, name := range names {
				used[name] = true
			}
			importRequest.Resources = make(map[string]domain.RuleResource, len(request.Resources))
			for name, resourceID := range request.Resources {
				provider, exists := ruleSets[name]
				if !exists || !used[name] || resourceID == "" {
					fail(w, http.StatusUnprocessableEntity, fmt.Sprintf("映射项 %q 不对应一个已声明且被规则使用的 sing-box 规则集", name))
					return
				}
				var candidate ownedRuleResource
				if err := h.s.TenantGet(owner, "resources", resourceID, &candidate); err != nil || candidate.OwnerID != owner || candidate.RefreshStatus == "failed" || !importer.SingBoxRuleSetResourceMatches(provider, candidate.RuleResource) {
					fail(w, http.StatusUnprocessableEntity, "sing-box 规则集必须引用当前账号拥有且格式、地址、路径和更新间隔匹配的规则资源")
					return
				}
				if candidate.HasLocation("local") {
					if _, err := resolveAcceptedRuleFile(owner, candidate.RuleResource, h.s); err != nil {
						fail(w, http.StatusUnprocessableEntity, "规则集引用的文件版本无效")
						return
					}
				}
				importRequest.Resources[name] = candidate.RuleResource
			}
			for _, name := range names {
				if _, ok := request.Resources[name]; !ok {
					fail(w, http.StatusUnprocessableEntity, "请为每个已使用的 sing-box 规则集选择已接纳的规则资源")
					return
				}
			}
		}
	}
	if adapterID == "mihomo" && len(request.Resources) > 0 {
		providerNames, providers, providerErr := importer.MihomoUsedRuleProviders(importRequest.Content)
		if providerErr != nil {
			fail(w, http.StatusUnprocessableEntity, providerErr.Error())
			return
		}
		usedProviders := make(map[string]bool, len(providerNames))
		for _, name := range providerNames {
			usedProviders[name] = true
		}
		importRequest.Resources = make(map[string]domain.RuleResource, len(request.Resources))
		for providerName, resourceID := range request.Resources {
			provider, exists := providers[providerName]
			if !exists || !usedProviders[providerName] || resourceID == "" {
				fail(w, http.StatusUnprocessableEntity, fmt.Sprintf("映射项 %q 不对应一个已声明且被规则使用的 RULE-SET", providerName))
				return
			}
			var owned ownedRuleResource
			if err := h.s.TenantGet(owner, "resources", resourceID, &owned); err != nil || owned.OwnerID != owner || owned.RefreshStatus == "failed" {
				fail(w, http.StatusUnprocessableEntity, "规则集必须引用当前账号拥有且状态正常的规则资源")
				return
			}
			ownedFmt, _ := owned.FormatByKind(provider.Format)
			if ownedFmt.Format == "" {
				ownedFmt = owned.PrimaryFormat()
			}
			if ownedFmt.Location == "remote" {
				if provider.Type != "http" || ownedFmt.URL != provider.URL || owned.IntervalSeconds != provider.Interval || domain.ValidateRuleResource(owned.RuleResource) != nil {
					fail(w, http.StatusUnprocessableEntity, "远程规则集的地址、格式、行为或更新间隔与规则资源不一致")
					return
				}
			} else {
				if provider.Type == "http" && (owned.SourceURL != provider.URL || owned.SourceIntervalSeconds != provider.Interval) {
					fail(w, http.StatusUnprocessableEntity, "规则集来源地址或更新间隔与已接纳的规则文件不一致")
					return
				}
				if provider.Type == "file" && owned.SourceURL != "" {
					fail(w, http.StatusUnprocessableEntity, "本地规则集不能映射到远程规则文件")
					return
				}
				if _, err := resolveAcceptedRuleFile(owner, owned.RuleResource, h.s); err != nil {
					fail(w, http.StatusUnprocessableEntity, "规则集引用的文件版本无效")
					return
				}
			}
			mappedResource := owned.RuleResource
			if mappedResource.HasLocation("local") {
				mappedResource.IntervalSeconds = owned.SourceIntervalSeconds
			}
			importRequest.Resources[providerName] = mappedResource
		}
		for _, name := range providerNames {
			if _, ok := request.Resources[name]; !ok {
				fail(w, http.StatusUnprocessableEntity, "请为每个已使用的规则集选择已接纳的规则文件")
				return
			}
		}
	} else if adapterID == "mihomo" {
		providerNames, providers, providerErr := importer.MihomoUsedRuleProviders(importRequest.Content)
		if providerErr != nil {
			fail(w, http.StatusUnprocessableEntity, providerErr.Error())
			return
		}
		if len(providerNames) > 0 {
			stored, listErr := h.s.TenantList(owner, "resources")
			if listErr != nil {
				storeError(w, listErr)
				return
			}
			requirements := make([]nativeResourceRequirement, 0, len(providerNames))
			for _, name := range providerNames {
				provider, exists := providers[name]
				if !exists {
					fail(w, http.StatusUnprocessableEntity, fmt.Sprintf("RULE-SET %q 没有对应的 rule-provider", name))
					return
				}
				if provider.Type != "http" && provider.Type != "file" {
					fail(w, http.StatusUnprocessableEntity, "配置中的规则集类型无法导入")
					return
				}
				format := provider.Format
				if format == "yaml" {
					format = "mihomo-yaml"
				}
				if format == "text" {
					format = "mihomo-text"
				}
				requirement := nativeResourceRequirement{
					Name: name, Type: provider.Type, Behavior: provider.Behavior, Format: format,
					URL: provider.URL, Path: provider.Path, Interval: provider.Interval, Available: []nativeResourceOption{},
				}
				for _, raw := range stored {
					var candidate ownedRuleResource
					if json.Unmarshal(raw, &candidate) != nil || candidate.OwnerID != owner || candidate.RefreshStatus == "failed" {
						continue
					}
					candidateResource := candidate.RuleResource
					if candidateResource.HasLocation("local") {
						if provider.Type == "http" && (candidate.SourceURL != provider.URL || candidate.SourceIntervalSeconds != provider.Interval) {
							continue
						}
						if provider.Type == "file" && candidate.SourceURL != "" {
							continue
						}
						candidateResource.IntervalSeconds = candidate.SourceIntervalSeconds
					}
					if !importer.MihomoProviderResourceMatches(provider, candidateResource) {
						continue
					}
					if candidateResource.HasLocation("remote") {
						if domain.ValidateRuleResource(candidate.RuleResource) != nil {
							continue
						}
					} else {
						if _, err := resolveAcceptedRuleFile(owner, candidate.RuleResource, h.s); err != nil {
							continue
						}
					}
					label := candidate.Name
					if label == "" {
						label = candidate.ID
					}
					requirement.Available = append(requirement.Available, nativeResourceOption{ID: candidate.ID, Name: label})
				}
				requirements = append(requirements, requirement)
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, nativeProfileImportResponse{Requirements: requirements})
			return
		}
	}
	var ir domain.ClientProfileIR
	var warnings []importer.Diagnostic
	var err error
	switch adapterID {
	case "mihomo":
		ir, warnings, err = importer.ParseMihomoProfile(importRequest)
	case "sing-box":
		ir, warnings, err = importer.ParseSingBoxProfile(importRequest)
	case "xray":
		ir, warnings, err = importer.ParseXrayProfile(importRequest)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	profile := Profile{
		ID: request.ID, Name: ir.Name,
		Target: render.Target{AdapterID: adapterID},
		Mode:   render.FullConfig, IR: ir,
	}
	switch adapterID {
	case "mihomo":
		profile.Target.Version = render.MihomoVersion
	case "sing-box":
		profile.Target.Version = render.SingBoxVersion
	case "xray":
		profile.Target.Version = render.ClientXrayVersion
	}
	if _, err := renderProfileDraft(owner, profile, newTemplateInputs(h.s)); err != nil {
		fail(w, http.StatusUnprocessableEntity, adapterID+" 配置无法按当前规则完整生成："+err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, nativeProfileImportResponse{Profile: &profile, Warnings: warnings})
}
