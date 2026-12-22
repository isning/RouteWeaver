package httpapi

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/resources"
)

// withinPlatformResourceBudget admits only small local accepted bytes.
// It must run BEFORE materialization, whose VerifyRuleFile calls parse envelopes.
// Structured formats must also pass the small JSON/flat quoted YAML gates.
// Integrity verification remains in the ordinary materialization/freeze path;
// this gate does not assert native validity or fetch any remote source.
func withinPlatformResourceBudget(owner string, p Profile, inputs tenantRecordReader) bool {
	if len(p.IR.Resources) > 4 {
		return false
	}
	total := 0
	for _, ref := range p.IR.Resources {
		if !domain.ValidID(ref.ID) || (ref.OwnerID != "" && ref.OwnerID != owner) {
			return false
		}
		var head ownedRuleResource
		if inputs.TenantGet(owner, "resources", ref.ID, &head) != nil || head.ID != ref.ID || head.OwnerID != owner || head.RefreshStatus == "failed" {
			return false
		}
		headFmt := head.PrimaryFormat()
		if headFmt.Location != "local" || headFmt.AcceptedVersion == "" {
			return false
		}
		refFmt := ref.PrimaryFormat()
		version := headFmt.AcceptedVersion
		if ref.UpdatePolicy == "pinned" && refFmt.AcceptedVersion != "" {
			version = refFmt.AcceptedVersion
		}
		var file resources.RuleFile
		if inputs.TenantGet(owner, "resource-versions", version, &file) != nil || file.Resource.ID != ref.ID || file.Resource.OwnerID != owner {
			return false
		}
		fileFmt := file.Resource.PrimaryFormat()
		if fileFmt.AcceptedVersion != version || fileFmt.Location != "local" || fileFmt.URL != "" {
			return false
		}
		if len(file.Body) == 0 || len(file.Body) > 4096 || fileFmt.SizeBytes != int64(len(file.Body)) {
			return false
		}
		switch fileFmt.Format {
		case "mihomo-text", "surge-list", "srs", "mrs":
		case "sing-box-source":
			if !smallRuleJSON(file.Body) {
				return false
			}
		case "mihomo-yaml":
			if !smallRuleYAML(file.Body) {
				return false
			}
		default:
			return false
		}
		total += len(file.Body)
		if total > 16384 {
			return false
		}
		// Follow/head resolution verifies these fields before parsing. Requiring
		// equality here also ensures a supported body cannot hide a different format.
		if !(ref.UpdatePolicy == "pinned" && refFmt.AcceptedVersion != "") {
			if fileFmt.Digest != headFmt.Digest || fileFmt.Format != headFmt.Format || fileFmt.FormatVersion != headFmt.FormatVersion || fileFmt.Behavior != headFmt.Behavior || fileFmt.Path != headFmt.Path || fileFmt.SizeBytes != headFmt.SizeBytes {
				return false
			}
		}
	}
	return true
}
