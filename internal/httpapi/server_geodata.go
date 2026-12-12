package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/render"
)

type xrayGeoCatalog struct {
	GeoIP   []string            `json:"geoip"`
	GeoSite []string            `json:"geosite"`
	Attrs   map[string][]string `json:"geositeAttributes"`
}

func buildXrayGeoCatalog(artifacts []domain.Artifact) (xrayGeoCatalog, int, string) {
	catalog := xrayGeoCatalog{GeoIP: []string{}, GeoSite: []string{}, Attrs: map[string][]string{}}
	for _, artifact := range artifacts {
		data, err := controlprotocol.ArtifactBytes(artifact)
		if err != nil {
			return xrayGeoCatalog{}, http.StatusInternalServerError, "cannot read configured Xray geodata"
		}
		switch artifact.Path {
		case "geoip.dat":
			catalog.GeoIP, err = xrayGeoCodes(data)
		case "geosite.dat":
			catalog.GeoSite, catalog.Attrs, err = xrayGeoSiteCodes(data)
		}
		if err != nil {
			return xrayGeoCatalog{}, http.StatusInternalServerError, "configured Xray geodata is invalid"
		}
	}
	return catalog, 0, ""
}

func (h *server) registerXrayGeoCatalog(r chi.Router) {
	var (
		once      sync.Once
		catalog   xrayGeoCatalog
		errStatus int
		errMsg    string
	)
	r.Get("/admin/server-geodata/catalog", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			catalog, errStatus, errMsg = buildXrayGeoCatalog(h.opts.XrayGeoData)
		})
		if errStatus != 0 {
			fail(w, errStatus, errMsg)
			return
		}
		writeJSON(w, http.StatusOK, catalog)
	})
}

func xrayGeoCodes(data []byte) ([]string, error) {
	codes := map[string]bool{}
	err := walkProto(data, func(field, wire int, value []byte) error {
		if field != 1 || wire != 2 {
			return nil
		}
		code, err := protoStringField(value, 1)
		if err != nil || !validGeoCode(code) {
			return fmt.Errorf("invalid geodata code %q", code)
		}
		codes[code] = true
		if len(codes) > 20000 {
			return errors.New("geodata catalog exceeds category limit")
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("invalid geodata catalog: %w", err)
	}
	if len(codes) == 0 {
		return nil, errors.New("empty geodata catalog")
	}
	result := make([]string, 0, len(codes))
	for code := range codes {
		result = append(result, code)
	}
	sort.Strings(result)
	return result, nil
}

func xrayGeoSiteCodes(data []byte) ([]string, map[string][]string, error) {
	codeSet := map[string]bool{}
	attributeSet := map[string]map[string]bool{}
	attributeCount := 0
	err := walkProto(data, func(field, wire int, value []byte) error {
		if field != 1 || wire != 2 {
			return nil
		}
		code, err := protoStringField(value, 1)
		if err != nil || !validGeoCode(code) {
			return fmt.Errorf("invalid geodata code %q", code)
		}
		codeSet[code] = true
		if len(codeSet) > 20000 {
			return errors.New("geodata catalog exceeds category limit")
		}
		seen := map[string]bool{}
		if err := walkProto(value, func(field, wire int, nested []byte) error {
			if field != 2 || wire != 2 {
				return nil
			}
			return walkProto(nested, func(field, wire int, domain []byte) error {
				if field != 3 || wire != 2 {
					return nil
				}
				key, err := protoStringField(domain, 1)
				if err != nil || !validGeoCode(key) {
					return errors.New("invalid geosite attribute")
				}
				seen[key] = true
				return nil
			})
		}); err != nil {
			return err
		}
		if attributeSet[code] == nil {
			attributeSet[code] = map[string]bool{}
		}
		for key := range seen {
			if !attributeSet[code][key] {
				attributeSet[code][key] = true
				attributeCount++
				if attributeCount > 50000 {
					return errors.New("geodata catalog exceeds attribute limit")
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("invalid geodata catalog: %w", err)
	}
	if len(codeSet) == 0 {
		return nil, nil, errors.New("empty geodata catalog")
	}
	codes := make([]string, 0, len(codeSet))
	for code := range codeSet {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	attributes := make(map[string][]string, len(attributeSet))
	for code, set := range attributeSet {
		for attribute := range set {
			attributes[code] = append(attributes[code], attribute)
		}
		sort.Strings(attributes[code])
	}
	return codes, attributes, nil
}

func validGeoCode(value string) bool {
	if value == "" || len(value) > 80 || strings.TrimSpace(value) != value {
		return false
	}
	hasLetterOrDigit := false
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			hasLetterOrDigit = true
			continue
		}
		if r != '_' && r != '-' && r != '!' {
			return false
		}
	}
	return hasLetterOrDigit
}

func walkProto(data []byte, visit func(number, wire int, value []byte) error) error {
	for len(data) > 0 {
		key, n := consumeProtoVarint(data)
		if n <= 0 || key>>3 == 0 {
			return errors.New("invalid protobuf field")
		}
		data = data[n:]
		field, wire := int(key>>3), int(key&7)
		var value []byte
		switch wire {
		case 0:
			_, n = consumeProtoVarint(data)
			if n <= 0 {
				return errors.New("invalid protobuf varint")
			}
			value, data = data[:n], data[n:]
		case 1:
			if len(data) < 8 {
				return errors.New("invalid protobuf fixed64")
			}
			value, data = data[:8], data[8:]
		case 2:
			length, size := consumeProtoVarint(data)
			if size <= 0 || length > uint64(len(data)-size) {
				return errors.New("invalid protobuf length")
			}
			value, data = data[size:size+int(length)], data[size+int(length):]
		case 5:
			if len(data) < 4 {
				return errors.New("invalid protobuf fixed32")
			}
			value, data = data[:4], data[4:]
		default:
			return errors.New("unsupported protobuf wire type")
		}
		if err := visit(field, wire, value); err != nil {
			return err
		}
	}
	return nil
}

func consumeProtoVarint(data []byte) (uint64, int) {
	var value uint64
	for index, current := range data {
		if index == 10 || index == 9 && current > 1 {
			return 0, -1
		}
		value |= uint64(current&0x7f) << (7 * index)
		if current < 0x80 {
			return value, index + 1
		}
	}
	return 0, -1
}

func protoStringField(data []byte, wanted int) (string, error) {
	var result string
	found := false
	err := walkProto(data, func(field, wire int, value []byte) error {
		if field != wanted {
			return nil
		}
		if wire != 2 || found {
			return errors.New("invalid protobuf string")
		}
		result, found = string(value), true
		return nil
	})
	if err != nil || !found {
		return "", errors.New("missing protobuf string")
	}
	return result, nil
}

func (h *server) xrayGeoDataForDeployment(ir domain.ServerDeploymentIR) (map[string][]domain.Artifact, error) {
	result := map[string][]domain.Artifact{}
	for _, program := range ir.Programs {
		if !render.IsXrayServerAdapter(program.Instance.AdapterID) {
			continue
		}
		neededOps := map[string]bool{}
		var walkMatch func(expr domain.MatchExpression)
		walkMatch = func(expr domain.MatchExpression) {
			if expr.Op == "geoip" || expr.Op == "geosite" {
				neededOps[expr.Op] = true
			}
			for _, child := range expr.Children {
				walkMatch(child)
			}
		}
		for _, rule := range program.Rules {
			walkMatch(rule.Match)
		}
		for _, op := range []string{"geoip", "geosite"} {
			if !neededOps[op] {
				continue
			}
			name := op + ".dat"
			instance := program.Instance.ID
			hasFile := false
			for _, artifact := range result[instance] {
				hasFile = hasFile || artifact.Path == name
			}
			if hasFile {
				continue
			}
			for _, asset := range h.opts.XrayGeoData {
				if asset.Path == name {
					result[instance] = append(result[instance], asset)
					hasFile = true
					break
				}
			}
			if !hasFile {
				return nil, fmt.Errorf("Xray 核心 %s 的规则需要 %s，请先配置该数据文件", instance, name)
			}
		}
	}
	return result, nil
}

func serverPublicationGeoFingerprint(draft string, ir domain.ServerDeploymentIR, geo map[string][]domain.Artifact) string {
	current := serverPublicationFingerprint(draft, ir)
	if len(geo) == 0 {
		return current
	}
	return fleet.Fingerprint(struct {
		Configuration string
		GeoData       map[string][]domain.Artifact
	}{current, geo})
}
