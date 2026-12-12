package httpapi

import (
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"strings"
	"testing"
)

func TestPrincipalMigrationReceiptSizeIsBounded(t *testing.T) {
	p := preparedPrincipalMigration{Receipt: principalServiceMigration{OldDesired: map[string]controlprotocol.Desired{"core": {Artifacts: []domain.Artifact{{Path: "config.json", Content: strings.Repeat("x", maxPrincipalMigrationRecordBytes)}}}}}}
	if _, err := p.build(map[string]uint64{}); err == nil {
		t.Fatal("oversized recovery evidence accepted")
	}
}
