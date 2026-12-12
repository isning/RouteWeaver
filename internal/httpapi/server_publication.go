package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"routeweaver/internal/auth"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"slices"
	"strings"
	"time"
)

type serverPublicationRequest struct {
	OperationID         string `json:"operationId"`
	LeaseSeconds        int    `json:"leaseSeconds" minimum:"30" maximum:"3600"`
	AccessAllowed       *bool  `json:"accessAllowed" nullable:"false"`
	QuotaCertain        *bool  `json:"quotaCertain" nullable:"false"`
	ExpectedFingerprint string `json:"expectedFingerprint"`
}

func (h *server) publishServer(w http.ResponseWriter, r *http.Request) {
	var wire serverPublicationRequest
	if !decode(w, r, &wire) {
		return
	}
	if wire.AccessAllowed == nil || wire.QuotaCertain == nil {
		fail(w, 400, "explicit boolean acknowledgements are required")
		return
	}
	in := publicationInput{OperationID: wire.OperationID, publicationIntent: publicationIntent{LeaseSeconds: wire.LeaseSeconds, AccessAllowed: *wire.AccessAllowed, QuotaCertain: *wire.QuotaCertain, ExpectedFingerprint: wire.ExpectedFingerprint}}
	if !domain.ValidID(in.OperationID) || !domain.ValidID(chi.URLParam(r, "id")) || !validPublicationIntent(in.publicationIntent) {
		fail(w, 400, "bounded operation identity, checked fingerprint and explicit policy lease of 30–3600 seconds are required")
		return
	}
	a, err := h.newPublicationAttempt(r, in)
	if err != nil {
		writePublicationOperationalError(w, err)
		return
	}
	if h.replayPublication(w, a) {
		return
	}
	proof := preparedFleet{}
	var v ServerDeployment
	if e := h.fleetRead(&proof, "server-deployments", a.deploymentID, &v, false); e != nil {
		if e == store.ErrNotFound {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", "The saved deployment no longer exists; select a current deployment and review again.")
			return
		}
		writePublicationOperationalError(w, e)
		return
	}
	draftFingerprint := serverFingerprint(v.IR)
	geo, geoErr := h.xrayGeoDataForDeployment(v.IR)
	if geoErr != nil {
		h.rejectPublication(w, a, "PUBLICATION_REJECTED", geoErr.Error())
		return
	}
	currentFingerprint := serverPublicationGeoFingerprint(draftFingerprint, v.IR, geo)
	if in.ExpectedFingerprint == "" || in.ExpectedFingerprint != currentFingerprint {
		h.rejectPublication(w, a, "SERVER_DRAFT_CHANGED", "The configuration or user authorization changed. Check the deployment again before submitting.")
		return
	}
	if e := h.verifyServerInventory(v.IR); e != nil {
		var mismatch *serverInventoryMismatch
		if errors.As(e, &mismatch) {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", "The instance or listener inventory changed; reload and review the current deployment.")
		} else {
			writePublicationOperationalError(w, e)
		}
		return
	}
	// Denial must remain possible for legacy configurations that predate the
	// activation capacity bound. Never fall back from a failed normal render.
	var artifacts []domain.Artifact
	var e error
	if in.AccessAllowed {
		artifacts, e = render.DefaultServers().Render(v.IR)
	} else {
		artifacts, e = render.RenderForAccessDenial(v.IR)
	}
	if e != nil {
		h.rejectPublication(w, a, "PUBLICATION_REJECTED", "The deployment cannot be rendered; correct its configuration and review again.")
		return
	}
	if e = h.verifyServerTLSArtifactsWithProof(v.IR, artifacts, &proof); e != nil {
		var refusal *publicationRefusal
		if errors.As(e, &refusal) {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", refusal.detail)
		} else {
			writePublicationOperationalError(w, e)
		}
		return
	}
	enrollments := map[string]Enrollment{}
	for _, p := range v.IR.Programs {
		var en Enrollment
		if e := h.fleetRead(&proof, "instance-enrollments", p.Instance.ID, &en, false); e != nil && e != store.ErrNotFound {
			writePublicationOperationalError(w, e)
			return
		} else if e == store.ErrNotFound || en.Revoked || !time.Now().Before(en.ExpiresAt) {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", "A target enrollment is missing, revoked or expired; restore scoped enrollment and review again.")
			return
		}
		enrollments[p.Instance.ID] = en
	}
	result := publicationResult{OperationID: a.operationID, DeploymentID: a.deploymentID, Status: "publication-accepted", Instances: []publicationInstance{}}
	proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "publication-receipts", ID: a.receiptID})
	ids := []string{}
	desireds := map[string]controlprotocol.Desired{}
	serviceIntents := map[string]serviceIntent{}
	manifests := map[string]domain.PublishedManifest{}
	ownershipProofs := map[string]instanceOwnership{}
	for _, p := range v.IR.Programs {
		proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "managed-endpoints", ID: p.Listener.ID, Expected: p.Listener})
		if _, exists := ownershipProofs[p.Instance.ID]; exists {
			continue
		}
		writes, err := h.prepareInstanceOwnership(&proof, p.Instance.ID, v.ID, "configure")
		if err != nil {
			var ownership *ownershipConflict
			if errors.As(err, &ownership) {
				h.rejectPublication(w, a, "PUBLICATION_REJECTED", "A target is owned by another deployment or has a conflicting operation; review target ownership before submitting.")
			} else {
				writePublicationOperationalError(w, err)
			}
			return
		}
		ownershipProofs[p.Instance.ID] = writes
		proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "core-instances", ID: p.Instance.ID, Expected: p.Instance})
	}
	for _, p := range v.IR.Programs {
		if _, exists := desireds[p.Instance.ID]; exists {
			continue
		}
		parts := []domain.Artifact{}
		for _, artifact := range artifacts {
			prefix := p.Instance.ID + "/"
			if strings.HasPrefix(artifact.Path, prefix) {
				parts = append(parts, domain.Artifact{Path: strings.TrimPrefix(artifact.Path, prefix), Content: artifact.Content})
			}
		}
		parts = append(parts, geo[p.Instance.ID]...)
		digest, e := controlprotocol.ArtifactDigest(parts)
		if e != nil {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", "The artifact package is invalid; correct the deployment and review again.")
			return
		}
		revision, e := auth.Token()
		if e != nil {
			fail(w, 500, "cannot create revision")
			return
		}
		operation, e := auth.Token()
		if e != nil {
			fail(w, 500, "cannot create operation")
			return
		}
		now := time.Now().UTC()
		enrollment := enrollments[p.Instance.ID]
		desired := controlprotocol.Desired{Scope: enrollment.Scope, AdapterID: p.Instance.AdapterID, CoreVersion: p.Instance.Version, RevisionID: "rev_" + revision, OperationID: "op_" + operation, Digest: digest, EntryFile: "config.json", Artifacts: parts, Lease: controlprotocol.PolicyLease{Revision: v.IR.TopologyRevision, IssuedAt: now, ExpiresAt: now.Add(time.Duration(in.LeaseSeconds) * time.Second), AccessAllowed: in.AccessAllowed, QuotaCertain: in.QuotaCertain}}
		manifest, err := h.preparePublishedManifest(&proof, v, desired)
		if err != nil {
			var refusal *publicationRefusal
			var path *publishedPathRefusal
			if errors.As(err, &refusal) {
				h.rejectPublication(w, a, "PUBLICATION_REJECTED", refusal.detail)
			} else if errors.As(err, &path) {
				h.rejectPublication(w, a, "PUBLICATION_REJECTED", "A published route no longer matches the deployment; review the route and forwarding path.")
			} else {
				writePublicationOperationalError(w, err)
			}
			return
		}
		var previousService serviceIntent
		if e = h.fleetRead(&proof, "agent-service-intents", p.Instance.ID, &previousService, true); e != nil {
			writePublicationOperationalError(w, e)
			return
		}
		serviceIntents[p.Instance.ID] = previousService
		ids = append(ids, p.Instance.ID)
		desireds[p.Instance.ID] = desired
		manifests[p.Instance.ID] = manifest
		proof.Compares = append(proof.Compares, store.RecordCompare{Kind: "published-manifests", ID: desired.RevisionID})
	}
	_, e = h.s.CompareSetsAndGenerateRecords("agent-desired", ids, proof.Compares, proof.Sets, func(generations map[string]uint64) ([]store.RecordWrite, error) {
		writes := []store.RecordWrite{}
		for _, id := range ids {
			ownership, err := ownershipProofs[id].queueWrites(id, "configure", generations[id])
			if err != nil {
				return nil, err
			}
			writes = append(writes, ownership...)
			desired := desireds[id]
			desired.Generation = generations[id]
			if previousService := serviceIntents[id]; previousService.ID != "" {
				previousService.Running = false
				previousService.Status = "disabled"
				previousService.Current = desired.Identity()
				previousService.PendingRefresh = nil
				writes = append(writes, store.RecordWrite{Kind: "agent-service-intents", ID: id, Value: previousService})
			}
			manifest := manifests[id]
			manifest.Identity.Generation = generations[id]
			result.Instances = append(result.Instances, publicationInstance{InstanceID: id, Generation: fmt.Sprintf("%d", generations[id]), OperationID: desired.OperationID, RevisionID: desired.RevisionID})
			writes = append(writes, store.RecordWrite{Kind: "agent-desired", ID: id, Value: desired}, store.RecordWrite{Kind: "published-manifests", ID: desired.RevisionID, Value: manifest})
		}
		writes = append(writes, store.RecordWrite{Kind: "publication-receipts", ID: a.receiptID, Value: a.receipt(result)})
		return writes, nil
	})
	if e != nil {
		if h.replayPublication(w, a) {
			return
		}
		var ownership *ownershipConflict
		if errors.As(e, &ownership) || errors.Is(e, store.ErrConflict) {
			h.rejectPublication(w, a, "PUBLICATION_REJECTED", "Publication inputs or target ownership changed; reload and review before submitting again.")
		} else {
			writePublicationOperationalError(w, e)
		}
		return
	}

	if e = h.s.Audit(current(r).Account.ID, "deployment.queued", v.ID); e != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	writeJSON(w, 200, result)
}

func serverFingerprint(ir domain.ServerDeploymentIR) string {
	b, _ := json.Marshal(ir)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func serverPublicationFingerprint(draft string, reviewed domain.ServerDeploymentIR) string {
	effective := serverFingerprint(reviewed)
	if draft == effective {
		return draft
	}
	sum := sha256.Sum256([]byte(draft + effective))
	return hex.EncodeToString(sum[:])
}

// Protocol inventory must not advertise a listener the selected core cannot run.
func validateProtocolEndpointTarget(v domain.ManagedEndpoint, instance domain.CoreInstance) error {
	if slices.Contains([]string{"tun", "port-forward", "redirect", "tproxy", "cloudflared", "naive", "openvpn"}, v.Connection.Protocol) {
		return fmt.Errorf("%s listener is unsupported on managed server cores", strings.ToUpper(v.Connection.Protocol))
	}
	if v.Connection.Transport != nil && v.Connection.Transport.GRPCMultiMode && !render.IsXrayServerAdapter(instance.AdapterID) {
		return fmt.Errorf("GRPC_MULTI_MODE_UNSUPPORTED: select managed Xray")
	}
	if v.Connection.Transport != nil && v.Connection.Transport.Type == "xhttp" && !render.IsXrayServerAdapter(instance.AdapterID) {
		return fmt.Errorf("XHTTP_TARGET_UNSUPPORTED: select managed Xray")
	}
	ss2022Users := v.Connection.Protocol == "shadowsocks" && v.Authentication == "principals"
	if ss2022Users && render.IsXrayServerVersion(instance.AdapterID, instance.Version) && render.SupportsXraySS2022Principals(instance.Version) {
		return nil
	}
	if !ss2022Users && !slices.Contains([]string{"hysteria", "hysteria2", "anytls", "tuic", "snell", "mixed", "shadowtls"}, v.Connection.Protocol) {
		return nil
	}
	if render.IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return nil
	}
	if ss2022Users {
		return fmt.Errorf("SHADOWSOCKS_TARGET_UNSUPPORTED: select managed Xray or managed sing-box")
	}
	return fmt.Errorf("%s_TARGET_UNSUPPORTED: select managed sing-box", strings.ToUpper(v.Connection.Protocol))
}
