package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/domain"
)

const maxAgentArtifactBytes int64 = 512 << 20

var (
	supportedAgentTargets = []struct {
		os   string
		arch string
	}{
		{os: "linux", arch: "amd64"},
		{os: "linux", arch: "arm64"},
	}
	requiredAgentBinaries = []string{
		"routeweaver-node-agent",
		"routeweaver-xray",
		"routeweaver-sing-box",
	}
	agentEpochPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type agentArtifactBinary struct {
	Name      string `json:"name"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"sizeBytes"`
	path      string
}

type agentArtifactTarget struct {
	OS       string                `json:"os"`
	Arch     string                `json:"arch"`
	Binaries []agentArtifactBinary `json:"binaries"`
}

type agentArtifactsCatalog struct {
	ConfiguredOrigin string                `json:"configuredOrigin,omitempty"`
	Targets          []agentArtifactTarget `json:"targets"`
}

type cachedArtifactDigest struct {
	path      string
	sizeBytes int64
	modTime   int64
	sha256    string
}

type agentArtifactStore struct {
	mu    sync.Mutex
	cache map[string]cachedArtifactDigest
}

func newAgentArtifactStore() *agentArtifactStore {
	return &agentArtifactStore{cache: map[string]cachedArtifactDigest{}}
}

// ValidateAgentDistDir verifies that an explicitly configured directory exists
// and contains at least one complete target bundle of host binaries.
func ValidateAgentDistDir(dir string) error {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return errors.New("agent distribution directory is required")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("agent distribution directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("agent distribution path %q is not a directory", clean)
	}
	if !hasCompleteAgentBundle(clean) {
		return fmt.Errorf("agent distribution directory %q contains no complete target bundle (%s)", clean, strings.Join(requiredAgentBinaries, ", "))
	}
	return nil
}

func hasValidAgentBinary(path string) bool {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > maxAgentArtifactBytes {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	finfo, err := file.Stat()
	return err == nil && os.SameFile(linfo, finfo) && finfo.Mode().IsRegular() && finfo.Size() > 0 && finfo.Size() <= maxAgentArtifactBytes
}

func hasValidAgentBundleDir(dir string) bool {
	for _, name := range requiredAgentBinaries {
		if !hasValidAgentBinary(filepath.Join(dir, name)) {
			return false
		}
	}
	return true
}

func hasCompleteAgentBundle(clean string) bool {
	for _, target := range supportedAgentTargets {
		if hasValidAgentBundleDir(filepath.Join(clean, target.os, target.arch)) {
			return true
		}
	}
	if isAllowedAgentTarget(runtime.GOOS, runtime.GOARCH) && hasValidAgentBundleDir(clean) {
		return true
	}
	return false
}

func isAllowedAgentTarget(osName, arch string) bool {
	for _, target := range supportedAgentTargets {
		if target.os == osName && target.arch == arch {
			return true
		}
	}
	return false
}

func isAllowedAgentBinary(name string) bool {
	for _, candidate := range requiredAgentBinaries {
		if candidate == name {
			return true
		}
	}
	return false
}

func (s *agentArtifactStore) readBinary(path, name string) (agentArtifactBinary, bool) {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > maxAgentArtifactBytes {
		return agentArtifactBinary{}, false
	}
	modTime := linfo.ModTime().UnixNano()
	s.mu.Lock()
	cached, ok := s.cache[path]
	s.mu.Unlock()
	if ok && cached.sizeBytes == linfo.Size() && cached.modTime == modTime {
		return agentArtifactBinary{
			Name:      name,
			SHA256:    cached.sha256,
			SizeBytes: cached.sizeBytes,
			path:      path,
		}, true
	}

	file, err := os.Open(path)
	if err != nil {
		return agentArtifactBinary{}, false
	}
	defer file.Close()
	finfo, err := file.Stat()
	if err != nil || !os.SameFile(linfo, finfo) || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > maxAgentArtifactBytes {
		return agentArtifactBinary{}, false
	}
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(file, maxAgentArtifactBytes+1))
	if err != nil || written != finfo.Size() {
		return agentArtifactBinary{}, false
	}
	digest := hex.EncodeToString(hash.Sum(nil))

	s.mu.Lock()
	s.cache[path] = cachedArtifactDigest{
		path:      path,
		sizeBytes: written,
		modTime:   finfo.ModTime().UnixNano(),
		sha256:    digest,
	}
	s.mu.Unlock()

	return agentArtifactBinary{
		Name:      name,
		SHA256:    digest,
		SizeBytes: written,
		path:      path,
	}, true
}

func (s *agentArtifactStore) scanBundle(dir, osName, arch string) (agentArtifactTarget, bool) {
	binaries := make([]agentArtifactBinary, 0, len(requiredAgentBinaries))
	for _, name := range requiredAgentBinaries {
		entry, ok := s.readBinary(filepath.Join(dir, name), name)
		if !ok {
			return agentArtifactTarget{}, false
		}
		binaries = append(binaries, entry)
	}
	return agentArtifactTarget{
		OS:       osName,
		Arch:     arch,
		Binaries: binaries,
	}, true
}

func (s *agentArtifactStore) scan(distDir string) []agentArtifactTarget {
	clean := strings.TrimSpace(distDir)
	if clean == "" {
		return nil
	}
	targets := []agentArtifactTarget{}
	found := map[string]struct{}{}
	for _, target := range supportedAgentTargets {
		subDir := filepath.Join(clean, target.os, target.arch)
		if bundle, ok := s.scanBundle(subDir, target.os, target.arch); ok {
			targets = append(targets, bundle)
			found[target.os+"/"+target.arch] = struct{}{}
		}
	}
	if isAllowedAgentTarget(runtime.GOOS, runtime.GOARCH) {
		key := runtime.GOOS + "/" + runtime.GOARCH
		if _, exists := found[key]; !exists {
			if bundle, ok := s.scanBundle(clean, runtime.GOOS, runtime.GOARCH); ok {
				targets = append(targets, bundle)
			}
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].OS != targets[j].OS {
			return targets[i].OS < targets[j].OS
		}
		return targets[i].Arch < targets[j].Arch
	})
	return targets
}

func (s *agentArtifactStore) findTarget(distDir, osName, arch string) (agentArtifactTarget, []string, bool) {
	targets := s.scan(distDir)
	available := make([]string, 0, len(targets))
	var matched agentArtifactTarget
	var ok bool
	for _, target := range targets {
		available = append(available, target.OS+"/"+target.Arch)
		if target.OS == osName && target.Arch == arch {
			matched = target
			ok = true
		}
	}
	return matched, available, ok
}

func (h *server) registerHostAgentArtifacts(r chi.Router) {
	r.Get("/agent/hosts/{nodeId}/install.sh", func(w http.ResponseWriter, r *http.Request) {
		parent, ok := h.hostAgentIdentity(w, r)
		if !ok {
			return
		}
		if !domain.ValidID(parent.NodeID) || !agentEpochPattern.MatchString(parent.EnrollmentEpoch) {
			fail(w, 400, "invalid host enrollment scope")
			return
		}
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, renderHostInstallScript(parent.NodeID, parent.EnrollmentEpoch))
	})

	r.Get("/agent/hosts/{nodeId}/artifacts/{os}/{arch}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := h.hostAgentIdentity(w, r); !ok {
			return
		}
		osName := chi.URLParam(r, "os")
		arch := chi.URLParam(r, "arch")
		if !isAllowedAgentTarget(osName, arch) {
			fail(w, 404, "unsupported agent target platform")
			return
		}
		target, available, ok := h.agentArtifacts.findTarget(h.opts.AgentDistDir, osName, arch)
		if !ok {
			if len(available) == 0 {
				fail(w, 404, "no node agent artifacts configured on control plane")
				return
			}
			fail(w, 404, fmt.Sprintf("agent artifacts unavailable for %s/%s (available: %s)", osName, arch, strings.Join(available, ", ")))
			return
		}
		if r.URL.Query().Get("format") == "sha256" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			for _, b := range target.Binaries {
				_, _ = fmt.Fprintf(w, "%s  %s\n", b.SHA256, b.Name)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, target)
	})

	r.Get("/agent/hosts/{nodeId}/artifacts/{os}/{arch}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := h.hostAgentIdentity(w, r); !ok {
			return
		}
		osName := chi.URLParam(r, "os")
		arch := chi.URLParam(r, "arch")
		name := chi.URLParam(r, "name")
		if !isAllowedAgentTarget(osName, arch) || !isAllowedAgentBinary(name) {
			fail(w, 404, "unknown agent artifact")
			return
		}
		target, _, ok := h.agentArtifacts.findTarget(h.opts.AgentDistDir, osName, arch)
		if !ok {
			fail(w, 404, "agent artifact target unavailable")
			return
		}
		var selected agentArtifactBinary
		found := false
		for _, item := range target.Binaries {
			if item.Name == name {
				selected = item
				found = true
				break
			}
		}
		if !found {
			fail(w, 404, "agent artifact binary missing")
			return
		}
		linfo, err := os.Lstat(selected.path)
		if err != nil || !linfo.Mode().IsRegular() || linfo.Size() != selected.SizeBytes {
			fail(w, 404, "agent artifact unavailable")
			return
		}
		file, err := os.Open(selected.path)
		if err != nil {
			fail(w, 404, "agent artifact unavailable")
			return
		}
		defer file.Close()
		finfo, err := file.Stat()
		if err != nil || !os.SameFile(linfo, finfo) || !finfo.Mode().IsRegular() || finfo.Size() != selected.SizeBytes {
			fail(w, 404, "agent artifact changed during read")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", selected.Name))
		w.Header().Set("X-RouteWeaver-SHA256", selected.SHA256)
		w.Header().Set("Cache-Control", "no-store")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		http.ServeContent(w, r, selected.Name, time.Time{}, file)
	})
}

func (h *server) registerHostAgentArtifactsAdmin(r chi.Router) {
	r.Get("/agent/artifacts", func(w http.ResponseWriter, r *http.Request) {
		targets := h.agentArtifacts.scan(h.opts.AgentDistDir)
		if targets == nil {
			targets = []agentArtifactTarget{}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, agentArtifactsCatalog{
			ConfiguredOrigin: h.opts.PublicOrigin,
			Targets:          targets,
		})
	})
}

func renderHostInstallScript(nodeID, epoch string) string {
	return fmt.Sprintf(`#!/bin/sh
set -eu

NODE_ID='%s'
ENROLLMENT_EPOCH='%s'
TOKEN_FILE="/etc/routeweaver/agent.token"
CONTROL_PLANE=""
ALLOW_LOOPBACK_HTTP=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --control-plane)
      [ "$#" -ge 2 ] || { echo "missing --control-plane value" >&2; exit 2; }
      CONTROL_PLANE="$2"
      shift 2
      ;;
    --token-file)
      [ "$#" -ge 2 ] || { echo "missing --token-file value" >&2; exit 2; }
      TOKEN_FILE="$2"
      shift 2
      ;;
    --allow-loopback-http)
      ALLOW_LOOPBACK_HTTP=1
      shift
      ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
done

case "$TOKEN_FILE" in
  ""|*"'"*|*'\'*|*'%%'*|*[[:cntrl:]]*)
    echo "invalid --token-file path (must not be empty or contain single quotes, backslashes, percent signs, or control characters)" >&2
    exit 2
    ;;
esac

[ -n "$CONTROL_PLANE" ] || { echo "missing --control-plane" >&2; exit 2; }
CONTROL_PLANE="${CONTROL_PLANE%%/}"

case "$CONTROL_PLANE" in
  "")
    echo "missing --control-plane" >&2; exit 2 ;;
  *[![:alnum:]._:/\[\]-]*|*://*/*)
    echo "invalid --control-plane origin (expected scheme://host[:port] with no path)" >&2
    exit 2
    ;;
  https://?*)
    ;;
  http://127.0.0.1|http://127.0.0.1:[0-9]*|http://localhost|http://localhost:[0-9]*|http://\[::1\]|http://\[::1\]:[0-9]*)
    [ "$ALLOW_LOOPBACK_HTTP" -eq 1 ] || {
      echo "plain HTTP loopback requires --allow-loopback-http" >&2
      exit 2
    }
    ;;
  *)
    echo "invalid --control-plane origin (must be https://... or explicit loopback HTTP for local testing)" >&2
    exit 2
    ;;
esac

if [ "$(id -u)" -ne 0 ]; then
  echo "please run this installer as root (or via sudo)" >&2
  exit 1
fi

for cmd in curl install mkdir chmod cat uname; do
  command -v "$cmd" >/dev/null 2>&1 || {
    echo "required command not found: $cmd" >&2
    exit 1
  }
done

verify_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$1" && sha256sum -c "$2")
  elif command -v shasum >/dev/null 2>&1; then
    (cd "$1" && shasum -a 256 -c "$2")
  else
    echo "sha256sum or shasum is required to verify downloaded binaries" >&2
    exit 1
  fi
}

[ -r "$TOKEN_FILE" ] || {
  echo "token file not readable: $TOKEN_FILE" >&2
  exit 1
}
chmod 600 "$TOKEN_FILE"
TOKEN="$(tr -d '\r\n' < "$TOKEN_FILE")"
[ -n "$TOKEN" ] || {
  echo "token file is empty: $TOKEN_FILE" >&2
  exit 1
}

OS_RAW="$(uname -s)"
ARCH_RAW="$(uname -m)"
case "$OS_RAW" in
  Linux) OS_TARGET="linux" ;;
  *) echo "unsupported OS: $OS_RAW (only Linux is supported)" >&2; exit 1 ;;
esac
case "$ARCH_RAW" in
  x86_64|amd64) ARCH_TARGET="amd64" ;;
  aarch64|arm64) ARCH_TARGET="arm64" ;;
  *) echo "unsupported architecture: $ARCH_RAW" >&2; exit 1 ;;
esac

STAGE="$(mktemp -d)"
cleanup() { rm -rf "$STAGE"; }
trap cleanup EXIT INT TERM

umask 077
CURL_CFG="$STAGE/curl.cfg"
cat > "$CURL_CFG" <<EOF_CFG
header = "Authorization: Bearer $TOKEN"
header = "X-RouteWeaver-Node: $NODE_ID"
header = "X-RouteWeaver-Enrollment: $ENROLLMENT_EPOCH"
EOF_CFG

BASE_URL="$CONTROL_PLANE/api/agent/hosts/$NODE_ID/artifacts/$OS_TARGET/$ARCH_TARGET"
MANIFEST="$STAGE/SHA256SUMS"
curl -fsSL -K "$CURL_CFG" "$BASE_URL?format=sha256" -o "$MANIFEST"

for bin in routeweaver-node-agent routeweaver-xray routeweaver-sing-box; do
  grep -qE "^[0-9a-f]{64}  $bin\$" "$MANIFEST" || {
    echo "manifest missing verified checksum for $bin" >&2
    exit 1
  }
  curl -fsSL -K "$CURL_CFG" "$BASE_URL/$bin" -o "$STAGE/$bin"
done

verify_sha256 "$STAGE" "$MANIFEST"

install -d -m 0755 /usr/local/bin
for bin in routeweaver-node-agent routeweaver-xray routeweaver-sing-box; do
  install -m 0755 "$STAGE/$bin" "/usr/local/bin/$bin"
done

STATE_DIR="/var/lib/routeweaver/agent/$ENROLLMENT_EPOCH"
install -d -m 0700 /var/lib/routeweaver /var/lib/routeweaver/agent "$STATE_DIR"

EXTRA_FLAG=""
if [ "$ALLOW_LOOPBACK_HTTP" -eq 1 ]; then
  EXTRA_FLAG=" --allow-loopback-http"
fi

EXEC_CMD="/usr/local/bin/routeweaver-node-agent --mode host --service --node-id '$NODE_ID' --enrollment-epoch '$ENROLLMENT_EPOCH' --control-plane '$CONTROL_PLANE' --token-file '$TOKEN_FILE' --state-dir '$STATE_DIR' --managed-xray-binary /usr/local/bin/routeweaver-xray --managed-sing-box-binary /usr/local/bin/routeweaver-sing-box --max-policy-lease 1h --allow-local-process --observe-node$EXTRA_FLAG"

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  cat > /etc/systemd/system/routeweaver-agent.service <<EOF_UNIT
[Unit]
Description=RouteWeaver Host Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=$EXEC_CMD
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
EOF_UNIT
  systemctl daemon-reload
  systemctl enable --now routeweaver-agent.service
  systemctl restart routeweaver-agent.service
  echo "RouteWeaver host agent installed and started via systemd (routeweaver-agent.service)."
else
  echo "RouteWeaver binaries installed to /usr/local/bin. Systemd was not detected; start the agent manually with:"
  echo "  $EXEC_CMD"
fi
`, nodeID, epoch)
}
