// Package entrypolicy contains the credential-free wire contract between a
// managed entry runtime and an authoritative admission service. It deliberately
// imports no HTTP, storage, agent or proxy-core implementation.
package entrypolicy

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

const (
	SchemaVersion    = 1
	MaxLease         = 30 * time.Second
	RenewInterval    = 10 * time.Second
	MeasurementLayer = "managed-entry-admitted-payload"
)

type AdmissionRequest struct {
	AdmittedBytes     uint64 `json:"admittedBytes,string"`
	UploadBytes       uint64 `json:"uploadBytes,string,omitempty"`
	DownloadBytes     uint64 `json:"downloadBytes,string,omitempty"`
	DirectionsKnown   bool   `json:"directionsKnown,omitempty"`
	Final             bool   `json:"final"`
	EntryID           string `json:"entryId"`
	SubjectID         string `json:"subjectId"`
	CredentialVersion string `json:"credentialVersion"`
	ClientIP          string `json:"clientIp"`
	PresenceID        string `json:"presenceId"`
}

// Lease is an authoritative decision, not a process-local IP count. Renew by
// acquiring with the same PresenceID. A successful grant must include a stable
// lease ID, verified account/route attribution and a bounded expiry.
type Lease struct {
	ByteBudget   *uint64   `json:"byteBudget,string,omitempty"`
	Allowed      bool      `json:"allowed"`
	LeaseID      string    `json:"leaseId"`
	AccountID    string    `json:"accountId,omitempty"`
	RouteID      string    `json:"routeId,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Reason       string    `json:"reason,omitempty"`
	EntryRateBPS int64     `json:"entryRateBps"`
}

type Admission interface {
	Acquire(context.Context, AdmissionRequest) (Lease, error)
	Release(context.Context, string) error
}

// Binding is private administrator-controlled sidecar data. SubjectID is an
// opaque native authenticated identity, not a caller-supplied account name.
type Binding struct {
	SubjectID         string `json:"subjectId"`
	AccountID         string `json:"accountId"`
	RouteID           string `json:"routeId"`
	EntryID           string `json:"entryId"`
	InboundTag        string `json:"inboundTag"`
	CredentialVersion string `json:"credentialVersion"`
	PolicyRevision    string `json:"policyRevision"`
	CycleID           string `json:"cycleId"`
	TransitRelay      bool   `json:"transitRelay,omitempty"`
}

type DestinationPolicy struct {
	AllowCIDRs []string `json:"allowCidrs,omitempty"`
}
type DestinationDNS struct {
	Address       string `json:"address"`
	Port          int    `json:"port,omitempty"`
	Transport     string `json:"transport,omitempty"`
	AddressFamily string `json:"addressFamily,omitempty"`
}

func (d DestinationDNS) Validate() error {
	if d == (DestinationDNS{}) {
		return nil
	}
	ip, err := netip.ParseAddr(d.Address)
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || d.Port < 0 || d.Port > 65535 {
		return errors.New("invalid managed destination DNS server")
	}
	if d.Transport != "" && d.Transport != "udp" && d.Transport != "tcp" {
		return errors.New("invalid managed destination DNS transport")
	}
	if d.AddressFamily != "" && d.AddressFamily != "ipv4" && d.AddressFamily != "ipv6" {
		return errors.New("invalid managed destination DNS address family")
	}
	return nil
}

type Descriptor struct {
	EntryDestinationPolicies map[string]DestinationPolicy `json:"entryDestinationPolicies,omitempty"`
	DestinationPolicy        DestinationPolicy            `json:"destinationPolicy"`
	SchemaVersion            int                          `json:"schemaVersion"`
	AdapterID                string                       `json:"adapterId"`
	RuntimeVersion           string                       `json:"runtimeVersion"`
	CoreVersion              string                       `json:"coreVersion"`
	Bindings                 []Binding                    `json:"bindings"`
	DestinationDNS           DestinationDNS               `json:"destinationDNS,omitzero"`
}

type Counter struct {
	CounterEpoch string `json:"counterEpoch"`
	Binding
	MeasurementLayer string `json:"measurementLayer"`
	UploadBytes      uint64 `json:"uploadBytes,string"`
	DownloadBytes    uint64 `json:"downloadBytes,string"`
	CumulativeBytes  uint64 `json:"cumulativeBytes,string"`
}

type Snapshot struct {
	LedgerMode     string    `json:"ledgerMode"`
	ObservedAt     time.Time `json:"observedAt"`
	AdapterID      string    `json:"adapterId"`
	RuntimeVersion string    `json:"runtimeVersion"`
	CounterEpoch   string    `json:"counterEpoch"`
	ActiveFlows    int       `json:"activeFlows"`
	RejectedFlows  uint64    `json:"rejectedFlows,string"`
	Counters       []Counter `json:"counters"`
}
