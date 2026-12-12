//go:build linux

package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type expectedListenerPorts struct {
	tcp, udp map[uint64]int
}

func (p expectedListenerPorts) empty() bool {
	return len(p.tcp) == 0 && len(p.udp) == 0
}

// Require owned sockets for HTTP/Mixed listeners delayed by packaged SSH keys.
func singBoxListenerReadiness(d Desired) expectedListenerPorts {
	if d.AdapterID != ManagedSingBoxID {
		return expectedListenerPorts{}
	}
	for _, artifact := range d.Artifacts {
		if artifact.Path != d.EntryFile {
			continue
		}
		var config struct {
			Inbounds []struct {
				Type    string `json:"type"`
				Tag     string `json:"tag"`
				Network string `json:"network"`
				Port    uint64 `json:"listen_port"`
			} `json:"inbounds"`
			Outbounds []struct {
				Type           string `json:"type"`
				PrivateKeyPath string `json:"private_key_path"`
			} `json:"outbounds"`
		}
		if json.Unmarshal([]byte(artifact.Content), &config) != nil {
			return expectedListenerPorts{}
		}
		usesKeyFile := false
		for _, outbound := range config.Outbounds {
			usesKeyFile = usesKeyFile || outbound.Type == "ssh" && strings.HasPrefix(outbound.PrivateKeyPath, "ssh-keys/")
		}
		ports := expectedListenerPorts{tcp: map[uint64]int{}, udp: map[uint64]int{}}
		for _, inbound := range config.Inbounds {
			if inbound.Port == 0 || inbound.Port > 65535 {
				continue
			}
			switch inbound.Type {
			case "http", "mixed":
				if usesKeyFile {
					ports.tcp[inbound.Port]++
				}
			}
		}
		return ports
	}
	return expectedListenerPorts{}
}

func processOwnsListeners(pid int, expected expectedListenerPorts) bool {
	root := fmt.Sprintf("/proc/%d", pid)
	files, err := os.ReadDir(filepath.Join(root, "fd"))
	if err != nil {
		return false
	}
	owned := map[string]bool{}
	for _, file := range files {
		target, err := os.Readlink(filepath.Join(root, "fd", file.Name()))
		if err == nil && strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
			owned[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = true
		}
	}
	return ownsPorts(root, owned, "tcp", "0A", expected.tcp) &&
		ownsPorts(root, owned, "udp", "07", expected.udp)
}

func ownsPorts(root string, owned map[string]bool, transport, state string, expected map[uint64]int) bool {
	if len(expected) == 0 {
		return true
	}
	found := map[uint64]int{}
	for _, name := range []string{transport, transport + "6"} {
		data, err := os.ReadFile(filepath.Join(root, "net", name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != state || !owned[fields[9]] {
				continue
			}
			_, port, ok := strings.Cut(fields[1], ":")
			if value, err := strconv.ParseUint(port, 16, 16); ok && err == nil {
				found[value]++
			}
		}
	}
	for port, count := range expected {
		if found[port] < count {
			return false
		}
	}
	return true
}
