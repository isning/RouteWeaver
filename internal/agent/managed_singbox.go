package agent

import (
	"path/filepath"
	"strings"
	"time"

	"routeweaver/internal/entrypolicy"
)

// ManagedSingBoxID and ManagedSingBoxVersion identify the RouteWeaver managed
// sing-box runtime build embedding unchanged upstream sing-box v1.14.4.
const ManagedSingBoxID = entrypolicy.TerminalManagedSingBoxAdapter
const ManagedSingBoxVersion = entrypolicy.TerminalManagedSingBoxRuntime

func IsManagedAdapter(id string) bool {
	return id == ManagedXrayID || id == ManagedSingBoxID
}

func IsManagedRuntime(id, version string) bool {
	return (id == ManagedXrayID && version == ManagedXrayVersion) ||
		(id == ManagedSingBoxID && version == ManagedSingBoxVersion)
}

func init() {
	nativeRegistrations[ManagedSingBoxID+"@"+ManagedSingBoxVersion] = nativeRegistration{
		source: "https://github.com/SagerNet/sing-box/tree/v1.14.4",
		commands: NativeCommandSpec{
			PrepareProcess: prepareManagedPipes,
			VersionArgs:    []string{"version"},
			MatchVersion: func(out, version string) bool {
				return strings.TrimSpace(out) == "RouteWeaver managed-sing-box "+version+" sing-box 1.14.4"
			},
			ValidateArgs: func(s Staged) []string {
				return []string{"check", "--config", configPath(s), "--policy", filepath.Join(s.Directory, "entry-policy.json")}
			},
			RunArgs: func(s Staged) []string {
				return []string{"run", "--config", configPath(s), "--policy", filepath.Join(s.Directory, "entry-policy.json"), "--ipc", "pipes", "--journal-dir", ManagedJournalDirectory(s.Root)}
			},
		},
	}
}

func NewManagedSingBoxChecker(binary string, timeout time.Duration) (*NativeChecker, error) {
	return NewNativeChecker(ManagedSingBoxID, ManagedSingBoxVersion, binary, timeout)
}
