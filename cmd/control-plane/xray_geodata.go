package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/resources"
)

type xrayGeoDataSource struct {
	name   string
	path   string
	url    string
	sha256 string
}

func loadXrayGeoData(ctx context.Context, fetch func(context.Context, string) (resources.Result, error), sources []xrayGeoDataSource) ([]domain.Artifact, error) {
	var artifacts []domain.Artifact
	for _, source := range sources {
		data, err := source.read(ctx, fetch)
		if err != nil {
			return nil, fmt.Errorf("Xray %s: %w", source.name, err)
		}
		if data == nil && source.path == "" && source.url == "" {
			continue
		}
		if len(data) > controlprotocol.MaxGeoDataFileBytes {
			return nil, fmt.Errorf("Xray %s: file exceeds the %d MiB size limit", source.name, controlprotocol.MaxGeoDataFileBytes>>20)
		}
		artifact, err := controlprotocol.EncodeGeoDataArtifact(source.name, data)
		if err != nil {
			return nil, fmt.Errorf("Xray %s: %w", source.name, err)
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, nil
}

func (source xrayGeoDataSource) read(ctx context.Context, fetch func(context.Context, string) (resources.Result, error)) ([]byte, error) {
	if source.url == "" {
		if source.sha256 != "" {
			return nil, fmt.Errorf("a SHA-256 digest requires an HTTPS download source")
		}
		if source.path == "" {
			return nil, nil
		}
		reader, err := os.Open(source.path)
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		return io.ReadAll(io.LimitReader(reader, controlprotocol.MaxGeoDataFileBytes+1))
	}
	if source.path != "" {
		return nil, fmt.Errorf("select either a local file or an HTTPS download source")
	}
	digest, err := hex.DecodeString(source.sha256)
	if err != nil || len(digest) != sha256.Size {
		return nil, fmt.Errorf("the HTTPS download source requires a SHA-256 digest")
	}
	result, err := fetch(ctx, source.url)
	if err != nil {
		return nil, err
	}
	actual := sha256.Sum256(result.Body)
	if !bytes.Equal(actual[:], digest) {
		return nil, fmt.Errorf("downloaded file SHA-256 does not match")
	}
	return result.Body, nil
}
