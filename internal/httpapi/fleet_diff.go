package httpapi

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
)

func fleetConfigDiff(previous, next []domain.Artifact) []fleet.ConfigChange {
	old, new := map[string]domain.Artifact{}, map[string]domain.Artifact{}
	for _, a := range previous {
		old[a.Path] = a
	}
	for _, a := range next {
		new[a.Path] = a
	}
	out := []fleet.ConfigChange{}
	preview := func(artifact domain.Artifact) string {
		if artifact.Encoding != "" {
			return "[Binary artifact]"
		}
		if artifact.Content == "" {
			return ""
		}
		redacted := redactArtifact(artifact.Content)
		if len(redacted) > 16384 {
			return redacted[:16384] + "\n[Preview truncated]"
		}
		return redacted
	}
	for _, path := range fleet.ChangedArtifacts(previous, next) {
		out = append(out, fleet.ConfigChange{Path: path, Before: preview(old[path]), After: preview(new[path])})
	}
	return out
}
