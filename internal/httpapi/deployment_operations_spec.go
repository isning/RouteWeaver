package httpapi

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"routeweaver/internal/backup"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"routeweaver/internal/fleet"
	"routeweaver/internal/notifications"
	"routeweaver/internal/observability"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

// These operations use the existing Chi handlers for authorization, request
// decoding and transactions. Register their schemas in the same OpenAPI document.
func registerAdminOperationSpecs(api huma.API) {
	type copyResponse struct {
		ID            string         `json:"id"`
		Name          string         `json:"name"`
		IR            map[string]any `json:"ir" doc:"Redacted deployment configuration."`
		Status        string         `json:"status" enum:"draft"`
		Diagnostics   []string       `json:"diagnostics"`
		RevisionToken string         `json:"revisionToken"`
		UpdatedAt     time.Time      `json:"updatedAt"`
	}
	type detail struct {
		Detail string `json:"detail"`
	}
	spec := api.OpenAPI()
	content := func(value any) map[string]*huma.MediaType {
		return map[string]*huma.MediaType{
			"application/json": {Schema: spec.Components.Schemas.Schema(reflect.TypeOf(value), true, "")},
		}
	}
	registerSubscriptionManagementSpecs(spec, content, detail{})
	registerIPMetadataSpecs(spec, content, detail{})
	registerNetworkMonitorSpecs(spec, content, detail{})
	registerNodeObservabilitySpecs(spec, content, detail{})
	registerHostAgentSpecs(spec, content, detail{})
	registerServerCertificateSpecs(spec, content, detail{})
	registerListenerInventorySpecs(spec, content, detail{})
	registerTopologyInventorySpecs(spec, content, detail{})
	registerServerDeploymentSpecs(spec, content, detail{})
	registerBackupSpecs(spec, content, detail{})
	registerBackupRestoreSpecs(spec, content, detail{})
	registerCoreInstallSpecs(spec, content, detail{})
	registerCoreDiagnosticSpec(spec, content, detail{})
	registerRouteDiagnosticSpecs(spec, content, detail{})
	registerRawCoreLogSpecs(spec, content, detail{})
	registerFleetSpecs(spec, content, detail{})
	registerNotificationSpecs(spec, content, detail{})
	registerAccessPolicySpecs(spec, content, detail{})
	registerXrayGeoCatalogSpec(spec, content)
	for _, item := range []struct {
		path, operation, summary, description string
		input, output                         any
		status                                int
	}{
		{"/server-deployments/{id}/copy", "copy-server-deployment", "Copy a reviewed deployment",
			"Creates a draft without publishing it. A target creates a new core and listeners, requires a port for each listener, and requires explicit upstream and fallback addresses wherever configured, and requires new host-local bindings for listeners and connectors that have them. The new core does not inherit user credentials.",
			deploymentCopyRequest{}, copyResponse{}, http.StatusCreated},
		{"/published-routes/{id}/principals", "save-published-route-principal", "Issue or rotate a user entry",
			"Issues credentials for an authorized account on the route. Supply an existing entry ID and a fresh credential version to rotate it. Omitting credential values lets the platform generate them. The response contains entry metadata, and delivery requires a confirmed deployment.",
			publishedPrincipalInput{}, publishedPrincipalResult{}, http.StatusCreated},
		{"/published-routes/{id}/principals/batch", "create-published-route-principals", "Create user entries in a batch",
			"Creates 2–100 entries across the supplied accounts and the primary route plus any additional routes. Additional routes must use distinct listeners on the same core and deployment. Applies all assignments in one transaction. Entries stay pending until deployment is confirmed.",
			publishedPrincipalBatchRequest{}, publishedPrincipalBatchResponse{}, http.StatusCreated},
		{"/published-routes/{id}/principals/revoke-batch", "revoke-published-route-principals", "Revoke user entries in a batch",
			"Revokes 2–100 specified entry versions atomically. A routeId is required for entries on another route in the same core and deployment. Ordinary cores require applying the returned deployment IDs to revoke credentials at runtime.",
			publishedPrincipalRevocationRequest{}, publishedPrincipalRevocationResponse{}, http.StatusOK},
		{"/users/batch-quota", "set-batch-user-base-quota", "Set user base quota in a batch",
			"Administrator only. Sets the same base quota for the selected users atomically. History, usage and enabled state are preserved. Reductions that overlap issued budgets are rejected.", batchUserQuotaRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-enabled", "set-batch-user-enabled", "Enable or disable users in a batch",
			"Administrator only. Updates the enabled state for all selected users atomically. Disabling users blocks platform service and private converted subscription access.", batchUserEnabledRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-expiry", "set-batch-user-expiry", "Set expiry for existing user authorizations",
			"Administrator only. Updates only the expiration timestamp of each selected user's existing authorization in one transaction. An empty timestamp clears the expiration. Dates at or before any selected authorization's start are rejected.", batchUserExpiryRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-service-pause", "set-batch-user-service-paused", "Pause or resume platform service in a batch",
			"Administrator only. Updates the paused state of existing user authorizations atomically. Private converted subscription access remains available to enabled users.", batchUserServicePauseRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-service", "set-batch-user-service", "Assign a service plan in a batch",
			"Administrator only. Assigns one existing service plan to 2–100 users in one transaction. Existing authorizations keep their start, expiry, cycle anchor, pause state and personal overrides. Users without an authorization receive one starting now, with the plan's cycle anchored at assignment; prior usage history is preserved.", batchUserServiceRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-limit-override", "set-batch-user-limit-override", "Set or inherit user limits in a batch",
			"Administrator only. Sets one individual online-IP, concurrent-connection, or entry-rate limit for 2–100 users atomically. Entry rate is expressed in bytes per second. Value zero explicitly removes the limit; omitting value inherits each user's service/group policy. All users must have an existing authorization.", batchUserLimitOverrideRequest{}, batchUserUpdateResponse{}, http.StatusOK},
		{"/users/batch-reset", "reset-batch-user-usage", "Reset current usage in a batch",
			"Administrator only. Preserves historical usage. Outstanding byte reservations block the entire batch. Retrying with the same operation ID, users and reason reuses the original reset boundary. A changed request with the same operation ID returns 409.", batchUserResetRequest{}, batchUserUpdateResponse{}, http.StatusOK},
	} {
		tag := "User management"
		var parameters []*huma.Param
		if strings.Contains(item.path, "{id}") {
			tag = "Deployment management"
			parameters = []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
		}
		responses := map[string]*huma.Response{
			strconv.Itoa(item.status): {Description: http.StatusText(item.status), Content: content(item.output)},
		}
		for _, status := range []int{400, 401, 403, 404, 409, 422, 500} {
			responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
		}
		spec.AddOperation(&huma.Operation{
			Method: http.MethodPost, Path: item.path, OperationID: item.operation,
			Summary: item.summary, Description: item.description,
			Tags:        []string{tag},
			Parameters:  parameters,
			RequestBody: &huma.RequestBody{Required: true, Content: content(item.input)},
			Responses:   responses,
		})
	}
	for _, item := range []struct {
		path, id, summary string
		output            any
		parameters        []*huma.Param
	}{
		{"/published-routes", "list-published-routes", "List published routes", []publishedRouteView{}, nil},
		{"/published-routes/{id}/resolve", "resolve-published-route", "Read published route status", publishedRouteView{},
			[]*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}},
	} {
		operation := &huma.Operation{
			Method: http.MethodGet, Path: item.path, OperationID: item.id, Summary: item.summary,
			Description: "Returns the saved path and the effective path confirmed by Agent observations, when available.",
			Tags:        []string{"Deployment management"}, Parameters: item.parameters,
			Responses: map[string]*huma.Response{"200": {Description: "Published route status", Content: content(item.output)}},
		}
		for _, status := range []int{401, 403, 404, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
		}
		spec.AddOperation(operation)
	}

	for _, item := range []struct {
		method, path, id, summary, description string
	}{
		{http.MethodPost, "/published-routes/preview", "preview-published-route", "Preview a published route",
			"Validates the selected path without saving or applying configuration."},
		{http.MethodPost, "/published-routes", "create-published-route", "Create a published route",
			"Saves the path without applying configuration. An existing route ID returns 409."},
		{http.MethodPut, "/published-routes/{id}", "update-published-route", "Update a published route",
			"Use the revisionToken from the last read as If-Match and repeat the path ID in the request body. A stale revision returns 409. An existing mixed path requires explicit hops."},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id, Summary: item.summary,
			Description: item.description, Tags: []string{"Deployment management"},
			RequestBody: &huma.RequestBody{Required: true, Content: content(publishedRouteInput{})},
			Responses:   map[string]*huma.Response{"200": {Description: "Published route status", Content: content(publishedRouteView{})}},
		}
		if item.method == http.MethodPut {
			operation.Parameters = []*huma.Param{
				{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
				{Name: "If-Match", In: "header", Required: true, Schema: &huma.Schema{Type: "string"}},
			}
		}
		for _, status := range []int{400, 401, 403, 404, 409, 422, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
		}
		spec.AddOperation(operation)
	}

	type pathSelectionCommit struct {
		ExpectedRouteRevision string                     `json:"expectedRouteRevision"`
		Hops                  []domain.PublishedRouteHop `json:"hops"`
		ReviewToken           string                     `json:"reviewToken"`
	}
	type exitChangeCommit struct {
		ReplacementEndpointID      string                   `json:"replacementEndpointId"`
		TLS                        *domain.ServerTLSOptions `json:"tls,omitempty" writeOnly:"true"`
		ExpectedRouteRevision      string                   `json:"expectedRouteRevision"`
		ExpectedDeploymentRevision string                   `json:"expectedDeploymentRevision"`
		ReviewToken                string                   `json:"reviewToken"`
		OperationID                string                   `json:"operationId"`
	}
	type routeChangeProblem struct {
		Code   string `json:"code,omitempty"`
		Detail string `json:"detail"`
	}
	for _, item := range []struct {
		suffix, id, summary, description string
		input, output                    any
	}{
		{"/path-selection/preview", "preview-published-path-selection", "Review a replacement path",
			"Submit the current route revision and ordered hops. Returns the before and after paths and a review token without saving changes.", pathSelectionInput{}, pathSelectionReview{}},
		{"/path-selection", "save-published-path-selection", "Save a reviewed replacement path",
			"Submit the same route revision and hops with the review token. A changed review returns 409. Saving does not apply the deployment.", pathSelectionCommit{}, pathSelectionReview{}},
		{"/retarget/preview", "preview-published-route-exit", "Review a replacement exit",
			"Submit the current route and deployment revisions with a replacement endpoint. Returns path changes, security changes and application readiness.", exitChangeInput{}, exitChangeReview{}},
		{"/retarget", "save-published-route-exit", "Save a reviewed replacement exit",
			"Submit the same revisions and endpoint with the review token and an operation ID. An identical retry with the same operation ID recovers the original result. Inspect status for draft-saved or draft-rejected before applying a deployment.", exitChangeCommit{}, exitChangeResult{}},
	} {
		responses := map[string]*huma.Response{
			"200": {Description: "Route change result", Content: content(item.output)},
		}
		for _, status := range []int{400, 401, 403, 404, 409, 422} {
			responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(routeChangeProblem{})}
		}
		spec.AddOperation(&huma.Operation{
			Method: http.MethodPost, Path: "/published-routes/{id}" + item.suffix,
			OperationID: item.id, Summary: item.summary, Description: item.description, Tags: []string{"Deployment management"},
			Parameters:  []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			RequestBody: &huma.RequestBody{Required: true, Content: content(item.input)}, Responses: responses,
		})
	}

	routeSchema := spec.Components.Schemas.SchemaFromRef(content(publishedRouteView{})["application/json"].Schema.Ref)
	routeSchema.Properties["effective"] = &huma.Schema{
		AnyOf: []*huma.Schema{routeSchema.Properties["effective"], {Type: "null"}},
	}

	listResponses := map[string]*huma.Response{
		"200": {Description: "User entries", Content: content([]platformEntrySummary{})},
	}
	for _, status := range []int{401, 403, 500} {
		listResponses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
	}
	spec.AddOperation(&huma.Operation{
		Method: http.MethodGet, Path: "/users/{id}/entries", OperationID: "list-user-entries",
		Summary: "List user entries", Tags: []string{"User management"},
		Description: "Returns entry metadata and status, including revoked entries.",
		Parameters: []*huma.Param{
			{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
		},
		Responses: listResponses,
	})

	revealResponses := map[string]*huma.Response{
		"200": {
			Description: "User entry with credentials", Content: content(PublicEntryGrant{}),
			Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}},
		},
	}
	for _, status := range []int{401, 403, 404, 409, 500, 503} {
		revealResponses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
	}
	spec.AddOperation(&huma.Operation{
		Method: http.MethodGet, Path: "/users/{id}/entries/{entryId}/reveal", OperationID: "reveal-user-entry",
		Summary: "Reveal user entry credentials", Tags: []string{"User management"},
		Description: "Returns sensitive connection parameters and audits access. Revoked entries return 404. Published entries whose deployment is not effective return 409.",
		Parameters: []*huma.Param{
			{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
			{Name: "entryId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
		},
		Responses: revealResponses,
	})

	responses := map[string]*huma.Response{
		"200": {Description: "Entry revoked", Content: content(entryRevocationResponse{})},
	}
	for _, status := range []int{401, 403, 404, 409, 500} {
		responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(detail{})}
	}
	spec.AddOperation(&huma.Operation{
		Method: http.MethodDelete, Path: "/users/{id}/entries/{entryId}", OperationID: "revoke-user-entry",
		Summary: "Revoke a user entry", Tags: []string{"User management"},
		Description: "Revokes delivery of this entry. When deploymentRequired is true, apply the updated deployment to revoke the credential on the running core.",
		Parameters: []*huma.Param{
			{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
			{Name: "entryId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}},
		},
		Responses: responses,
	})
}

func registerXrayGeoCatalogSpec(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType) {
	type response struct {
		GeoIP   []string            `json:"geoip"`
		GeoSite []string            `json:"geosite"`
		Attrs   map[string][]string `json:"geositeAttributes"`
	}
	spec.AddOperation(&huma.Operation{
		Method: http.MethodGet, Path: "/admin/server-geodata/catalog",
		OperationID: "read-xray-geodata-catalog",
		Summary:     "Read configured Xray geodata categories",
		Description: "Administrator only. Returns GeoIP and GeoSite categories from the configured Xray geodata artifacts. Empty lists mean that the corresponding artifact is not configured.",
		Tags:        []string{"Server routing"},
		Responses: map[string]*huma.Response{
			"200": {Description: http.StatusText(http.StatusOK), Content: content(response{})},
			"401": {Description: http.StatusText(http.StatusUnauthorized)},
			"403": {Description: http.StatusText(http.StatusForbidden), Content: content(struct {
				Detail string `json:"detail"`
			}{})},
			"500": {Description: http.StatusText(http.StatusInternalServerError), Content: content(struct {
				Detail string `json:"detail"`
			}{})},
		},
	})
}

func registerAccessPolicySpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	type policyPreviewRequest struct {
		Change       service.PolicyChange           `json:"change"`
		Precondition service.PolicyEditPrecondition `json:"precondition"`
	}
	type policyApplyRequest struct {
		Change   service.PolicyChange `json:"change"`
		Revision string               `json:"revision"`
	}
	type policyEditProblem struct {
		Code   string `json:"code,omitempty"`
		Detail string `json:"detail"`
	}
	contextContent := content(service.PolicyEditContext{})
	contextSchema := spec.Components.Schemas.SchemaFromRef(contextContent["application/json"].Schema.Ref)
	contextSchema.Properties["record"] = &huma.Schema{
		AnyOf: []*huma.Schema{contextSchema.Properties["record"], {Type: "null"}},
	}
	for _, kind := range []string{"service", "group", "entitlement"} {
		response := &huma.Response{
			Description: "Policy edit context", Content: contextContent,
			Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}},
		}
		operation := &huma.Operation{
			Method: http.MethodGet, Path: "/access-policy/edit-context/" + kind + "/{id}", OperationID: "open-policy-" + kind,
			Summary: "Read " + kind + " edit context", Tags: []string{"User management"},
			Description: "Returns the stored record and its edit precondition. A null record indicates that there is no stored authorization for the target.",
			Parameters:  []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			Responses:   map[string]*huma.Response{"200": response},
		}
		for _, status := range []int{400, 401, 403, 404, 409, 422, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(policyEditProblem{})}
		}
		spec.AddOperation(operation)
	}
	for _, item := range []struct {
		suffix, operation, summary, description string
		output                                  any
	}{
		{"/effective-policy", "get-user-effective-policy", "Read a user's effective access policy",
			"Returns effective limits, authorized routes and policy provenance for the user.", service.EffectivePolicy{}},
		{"/admission-status", "get-user-admission-status", "Read a user's current admission leases",
			"Reports unexpired admission reservations and their observed IP addresses, grouped by listener. Counts describe leases, not devices.", store.AdmissionStatus{}},
	} {
		response := &huma.Response{
			Description: "Current user access state", Content: content(item.output),
			Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}},
		}
		operation := &huma.Operation{
			Method: http.MethodGet, Path: "/users/{id}" + item.suffix, OperationID: item.operation,
			Summary: item.summary, Description: item.description, Tags: []string{"User management"},
			Parameters: []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			Responses:  map[string]*huma.Response{"200": response},
		}
		for _, status := range []int{401, 403, 404, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(operation)
	}

	previewInput := &huma.Schema{AnyOf: []*huma.Schema{
		content(policyPreviewRequest{})["application/json"].Schema,
		content(service.PolicyChange{})["application/json"].Schema,
	}}
	for _, item := range []struct {
		suffix, id, summary, description string
		input                            *huma.Schema
		failure                          any
	}{
		{"/preview", "preview-access-policy", "Review an access policy change",
			"Submit the proposed change and the edit-context precondition. A bare change is also accepted for deliberate replacement. Returns a revision and affected policies without saving.", previewInput, policyEditProblem{}},
		{"/apply", "apply-access-policy", "Apply a reviewed access policy change",
			"Submit the same change with the revision returned by preview. A stale review returns 409.", content(policyApplyRequest{})["application/json"].Schema, problem},
	} {
		operation := &huma.Operation{
			Method: http.MethodPost, Path: "/access-policy" + item.suffix, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"User management"},
			RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/json": {Schema: item.input}}},
			Responses:   map[string]*huma.Response{"200": {Description: "Access policy review or result", Content: content(service.PolicyPreview{})}},
		}
		for _, status := range []int{400, 401, 403, 404, 409, 422, 428, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(item.failure)}
		}
		spec.AddOperation(operation)
	}
}

func registerIPMetadataSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	spec.AddOperation(&huma.Operation{
		Method: http.MethodGet, Path: ipMetadataPath, OperationID: "get-ip-metadata",
		Summary: "Read the control plane IP metadata database status", Tags: []string{"Platform settings"},
		Responses: map[string]*huma.Response{
			"200": {Description: "Current database sources, availability and refresh status", Content: content(ipMetadataStatusView{})},
			"401": {Description: "Unauthorized", Content: content(problem)},
			"403": {Description: "Forbidden", Content: content(problem)},
		},
	})
	spec.AddOperation(&huma.Operation{
		Method: http.MethodPost, Path: ipMetadataPath + "/refresh", OperationID: "refresh-ip-metadata",
		Summary: "Request an IP metadata database update", Tags: []string{"Platform settings"},
		Description: "Requests an asynchronous check. Read database status to see when the check completes.",
		Responses: map[string]*huma.Response{
			"202": {Description: "Refresh requested", Content: content(ipMetadataRefreshView{})},
			"401": {Description: "Unauthorized", Content: content(problem)},
			"403": {Description: "Forbidden", Content: content(problem)},
			"409": {Description: "Automatic updates are unavailable", Content: content(problem)},
		},
	})
}

func registerSubscriptionManagementSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	type subscriptionTarget render.Target
	type outputView struct {
		ID                   string             `json:"id"`
		Name                 string             `json:"name"`
		ProfileID            string             `json:"profileId"`
		Target               subscriptionTarget `json:"target"`
		Mode                 string             `json:"mode"`
		Status               string             `json:"status"`
		PublishedAt          *time.Time         `json:"publishedAt,omitempty"`
		Revision             string             `json:"revision,omitempty"`
		TrafficAttribution   string             `json:"trafficAttribution"`
		CreationReviewDigest string             `json:"creationReviewDigest,omitempty"`
		RoutingSummary       *RoutingSummary    `json:"routingSummary,omitempty"`
		AccessRevision       string             `json:"accessRevision"`
		Delivery             string             `json:"delivery"`
		DeviceLimit          int                `json:"deviceLimit"`
		DownloadPath         string             `json:"downloadPath"`
		FeedPath             string             `json:"feedPath,omitempty"`
		BundlePath           string             `json:"bundlePath,omitempty"`
	}
	type outputAccessView struct {
		FeedPath        string `json:"feedPath"`
		FeedURL         string `json:"feedURL"`
		BundlePath      string `json:"bundlePath"`
		BundleURL       string `json:"bundleURL"`
		DownloadPath    string `json:"downloadPath"`
		Delivery        string `json:"delivery"`
		ConfigURL       string `json:"configURL,omitempty"`
		ShareLinksURL   string `json:"shareLinksURL,omitempty"`
		EncodedLinksURL string `json:"encodedLinksURL,omitempty"`
		HappURL         string `json:"happURL,omitempty"`
		XrayURL         string `json:"xrayURL,omitempty"`
		MihomoURL       string `json:"mihomoURL,omitempty"`
		SingBoxURL      string `json:"singBoxURL,omitempty"`
	}
	type outputCreationRequest struct {
		ID            string             `json:"id"`
		Name          string             `json:"name"`
		ProfileID     string             `json:"profileId"`
		Target        subscriptionTarget `json:"target"`
		Mode          string             `json:"mode"`
		PreviewDigest *string            `json:"previewDigest,omitempty"`
	}
	type reviewRequest struct {
		PreviewDigest *string `json:"previewDigest,omitempty"`
	}
	type fetchTrackingRequest struct {
		Enabled *bool `json:"enabled"`
	}
	pathParam := func(name string) *huma.Param {
		return &huma.Param{Name: name, In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}
	}
	response := func(status int, description string, value any) map[string]*huma.Response {
		return map[string]*huma.Response{strconv.Itoa(status): {Description: description, Content: content(value)}}
	}
	outputMutationErrors := func(responses map[string]*huma.Response) {
		for _, status := range []int{401, 403, 404, 409, 422, 500, 503} {
			responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
	}
	array := func(value any) *huma.Schema {
		schema := content(value)["application/json"].Schema
		return &huma.Schema{Type: "array", Items: schema}
	}
	for _, operation := range []*huma.Operation{
		{Method: http.MethodGet, Path: "/me/outputs", OperationID: "list-subscriptions", Summary: "List subscriptions", Description: "Returns the current account's subscriptions without exposing bearer tokens or rendered credentials.", Tags: []string{"Subscription management"}, Responses: response(200, "Subscriptions", []outputView{})},
		{Method: http.MethodPost, Path: "/me/outputs/preview", OperationID: "preview-subscription", Summary: "Review a subscription", Description: "Renders the requested profile and target for review. The returned previewDigest binds creation to the exact reviewed inputs; stale reviews must be repeated.", Tags: []string{"Subscription management"}, RequestBody: &huma.RequestBody{Required: true, Content: content(outputCreationRequest{})}, Responses: response(200, "Subscription preview", map[string]any{})},
		{Method: http.MethodPost, Path: "/me/outputs", OperationID: "create-subscription", Summary: "Create and publish a subscription", Description: "Creates a published subscription and returns bearer feed and bundle paths. When previewDigest is supplied, creation is bound to that exact review and conflicts if inputs changed.", Tags: []string{"Subscription management"}, RequestBody: &huma.RequestBody{Required: true, Content: content(outputCreationRequest{})}, Responses: response(201, "Created subscription and access paths", outputView{})},
		{Method: http.MethodGet, Path: "/me/outputs/{id}/access", OperationID: "get-subscription-access", Summary: "Read subscription links", Description: "Returns the current account's usable feed and compatible client links. These URLs contain a bearer token; treat the response as secret and do not cache it.", Tags: []string{"Subscription management"}, Parameters: []*huma.Param{pathParam("id")}, Responses: response(200, "Subscription access URLs", outputAccessView{})},
		{Method: http.MethodPost, Path: "/me/outputs/{id}/publish", OperationID: "publish-subscription", Summary: "Publish subscription changes", Description: "Renders and publishes the current profile revision. An optional previewDigest prevents publishing inputs that changed after review.", Tags: []string{"Subscription management"}, Parameters: []*huma.Param{pathParam("id")}, RequestBody: &huma.RequestBody{Content: content(reviewRequest{})}, Responses: response(200, "Published subscription", outputView{})},
		{Method: http.MethodPost, Path: "/me/outputs/{id}/rotate", OperationID: "rotate-subscription-link", Summary: "Rotate subscription link", Description: "Issues a new bearer token and invalidates the previous link. If-Match may contain the accessRevision from the last read to reject stale actions.", Tags: []string{"Subscription management"}, Parameters: []*huma.Param{pathParam("id"), {Name: "If-Match", In: "header", Schema: &huma.Schema{Type: "string"}}}, Responses: response(200, "New subscription access path", outputView{})},
		{Method: http.MethodPost, Path: "/me/outputs/{id}/revoke", OperationID: "revoke-subscription", Summary: "Revoke subscription link", Description: "Invalidates the current bearer link. If-Match may contain the accessRevision from the last read to reject stale actions.", Tags: []string{"Subscription management"}, Parameters: []*huma.Param{pathParam("id"), {Name: "If-Match", In: "header", Schema: &huma.Schema{Type: "string"}}}, Responses: response(200, "Revoked subscription", outputView{})},
		{Method: http.MethodDelete, Path: "/me/outputs/{id}", OperationID: "delete-subscription", Summary: "Delete subscription", Description: "Deletes a subscription, invalidates any active bearer link, and removes registered device slots. Independent subscriptions with active runtime credentials must be stopped first.", Tags: []string{"Subscription management"}, Parameters: []*huma.Param{pathParam("id"), {Name: "If-Match", In: "header", Schema: &huma.Schema{Type: "string"}}}, Responses: response(200, "Deleted subscription", map[string]any{})},
		{Method: http.MethodGet, Path: "/me/output-usage", OperationID: "read-subscription-usage", Summary: "Read subscription usage", Description: "Returns current-cycle attributed subscription usage and unattributed totals from a single ledger snapshot. No partial totals are returned when the ledger cannot be read.", Tags: []string{"Subscription management"}, Responses: response(200, "Subscription usage", store.OutputUsageInsights{})},
		{Method: http.MethodGet, Path: "/me/subscription-fetches", OperationID: "list-subscription-fetches", Summary: "List subscription fetch history", Description: "Returns bounded recent configuration deliveries. Source IP collection can be disabled; records do not include subscription tokens or User-Agent values.", Tags: []string{"Subscription management"}, Responses: response(200, "Subscription fetch history", store.SubscriptionFetchHistory{})},
		{Method: http.MethodPut, Path: "/me/subscription-fetches/tracking", OperationID: "set-subscription-fetch-tracking", Summary: "Set subscription fetch IP tracking", Description: "Enables or disables collection of source IP addresses for future subscription fetch records, then returns the current bounded history.", Tags: []string{"Subscription management"}, RequestBody: &huma.RequestBody{Required: true, Content: content(fetchTrackingRequest{})}, Responses: response(200, "Subscription fetch history", store.SubscriptionFetchHistory{})},
	} {
		if operation.OperationID == "get-subscription-access" || operation.OperationID == "create-subscription" || operation.OperationID == "rotate-subscription-link" {
			for _, status := range []string{"200", "201"} {
				if response := operation.Responses[status]; response != nil {
					response.Headers = map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}}
				}
			}
		}
		if operation.OperationID == "read-subscription-usage" || operation.OperationID == "list-subscription-fetches" || operation.OperationID == "set-subscription-fetch-tracking" {
			for _, response := range operation.Responses {
				response.Headers = map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}}
			}
		}
		if operation.Method == http.MethodGet && operation.Path == "/me/outputs" {
			operation.Responses["200"].Content["application/json"].Schema = array(outputView{})
		}
		outputMutationErrors(operation.Responses)
		spec.AddOperation(operation)
	}
	for _, item := range []struct {
		method, path, operation, summary, description string
		input, output                                 any
		extraStatuses                                 []int
	}{
		{http.MethodGet, subscriptionDeliveryPath, "get-subscription-delivery", "Read subscription delivery settings", "", nil, subscriptionDeliverySettings{}, nil},
		{http.MethodPut, subscriptionDeliveryPath, "update-subscription-delivery", "Update subscription delivery settings",
			"Updates supplied fields and returns the saved settings with a new revision. Use the revision from the last read or save. Omitted fields are preserved.",
			subscriptionDeliveryUpdate{}, subscriptionDeliverySettings{}, []int{400, 409}},
		{http.MethodGet, subscriptionOriginPath, "get-subscription-link-template", "Read the subscription link template",
			"Returns the effective link preview and latest settings revision.", nil, subscriptionOriginView{}, nil},
		{http.MethodPut, subscriptionOriginPath, "update-subscription-link-template", "Save the subscription link template",
			"Set applyImmediately to true and submit the revision from the last read or save as expectedRevision. The template takes effect on save.",
			subscriptionOriginUpdate{}, subscriptionOriginView{}, []int{400, 409}},
		{http.MethodPost, subscriptionOriginPath + "/verify", "verify-subscription-link-origin", "Check subscription link connectivity",
			"Checks the saved template origin or explicitly configured default subscription origin, records the result and advances the settings revision. After a failed check, read the current settings before retrying.",
			subscriptionOriginRevision{}, subscriptionOriginView{}, []int{400, 409, 422}},
		{http.MethodPut, "/me/outputs/{id}/device-limit", "set-subscription-device-limit", "Set a subscription device limit",
			"Limits configuration delivery to clients that send exactly one X-HWID header. This does not limit connections from configurations already imported by a client. A limit of zero disables device registration and the limit.",
			outputDeviceLimitRequest{}, map[string]any{}, []int{404, 409, 422, 503}},
		{http.MethodGet, "/me/outputs/{id}/devices", "list-subscription-devices", "List registered subscription devices",
			"Returns client-provided device metadata and opaque device IDs. Device fingerprints are not returned. Device identity depends on the client-provided X-HWID and may be changed by that client.",
			nil, subscriptionDevicesResponse{}, []int{404, 503}},
		{http.MethodDelete, "/me/outputs/{id}/devices", "clear-subscription-devices", "Clear registered subscription devices",
			"Removes all registered device slots for this subscription. This allows clients to register again at the next feed request; it does not revoke configurations already downloaded.",
			nil, subscriptionDevicesMutationResponse{}, []int{404, 409, 503}},
		{http.MethodDelete, "/me/outputs/{id}/devices/{deviceId}", "remove-subscription-device", "Remove a registered subscription device",
			"Removes one device slot for this subscription. The slot can be used again at the next feed request; this does not revoke configurations already downloaded.",
			nil, subscriptionDevicesMutationResponse{}, []int{404, 409, 503}},
		{http.MethodGet, "/me/sources/{id}/snapshot/reveal", "reveal-accepted-source-snapshot", "Read an accepted subscription snapshot",
			"Returns only the current account's enabled, accepted node snapshot for explicit server-egress import. Credentials are included in this audited, no-store response; the source URL and raw feed are omitted. A changed snapshot must be reviewed and imported again.",
			nil, domain.SourceSnapshot{}, []int{404, 409, 503}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.operation,
			Summary: item.summary, Description: item.description, Tags: []string{"Subscription management"},
			Responses: map[string]*huma.Response{
				"200": {Description: "Subscription settings", Content: content(item.output)},
			},
		}
		for _, segment := range strings.Split(item.path, "/") {
			if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
				name := strings.TrimSuffix(strings.TrimPrefix(segment, "{"), "}")
				operation.Parameters = append(operation.Parameters, &huma.Param{Name: name, In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
			}
		}
		if item.operation == "reveal-accepted-source-snapshot" {
			operation.Responses["200"].Headers = map[string]*huma.Header{
				"Cache-Control": {Description: "Sensitive snapshot response is not cacheable (no-store).", Schema: &huma.Schema{Type: "string"}},
			}
		}
		for _, status := range append([]int{401, 403, 500}, item.extraStatuses...) {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		spec.AddOperation(operation)
	}
}

func registerServerDeploymentSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	type deploymentSummary struct {
		ID            string         `json:"id"`
		Name          string         `json:"name"`
		IR            map[string]any `json:"ir" doc:"Redacted deployment configuration."`
		Status        string         `json:"status"`
		Diagnostics   []string       `json:"diagnostics"`
		RevisionToken string         `json:"revisionToken"`
		UpdatedAt     time.Time      `json:"updatedAt"`
	}
	type deploymentReveal struct {
		ServerDeployment
		RevisionToken string `json:"revisionToken"`
	}
	// Draft requests may omit fields filled by the server, even though the
	// returned record always includes them.
	saveSchema := spec.Components.Schemas.Schema(reflect.TypeOf(serverDeploymentSave{}), false, "")
	saveSchema.Required = []string{"name"}
	for _, item := range []struct {
		method, suffix, id, summary, description string
		input, output                            any
		failures                                 []int
	}{
		{http.MethodGet, "", "list-server-deployments", "List saved deployments",
			"Returns redacted deployment records and their revisions.", nil, deploymentSummary{}, []int{500}},
		{http.MethodGet, "/{id}", "get-server-deployment", "Read a saved deployment",
			"Returns the redacted deployment and its current revision.", nil, deploymentSummary{}, []int{404}},
		{http.MethodGet, "/{id}/reveal", "reveal-server-deployment", "Read an editable deployment",
			"Returns the configuration including sensitive material. This access is audited.", nil, deploymentReveal{}, []int{404, 503}},
		{http.MethodPost, "", "create-server-deployment", "Save a new deployment draft",
			"Saves a draft and returns its redacted settings and revision.", serverDeploymentSave{}, deploymentSummary{}, []int{409}},
		{http.MethodPut, "/{id}", "update-server-deployment", "Save an existing deployment draft",
			"Use the current revision. Saving does not send a configuration to the Agent.", serverDeploymentSave{}, deploymentSummary{}, []int{404, 409}},
		{http.MethodPost, "/{id}/validate", "validate-server-deployment", "Check a saved deployment revision",
			"Renders a redacted preview and returns a publication fingerprint if valid. This check does not run the native core.", nil, serverDeploymentValidation{}, []int{404, 409, 422}},
		{http.MethodPost, "/{id}/publish", "publish-server-deployment", "Submit a checked configuration",
			"Use the fingerprint from validation and a stable operation ID. The response is a submission receipt. Read instance state to confirm application.", serverPublicationRequest{}, publicationResult{}, []int{409, 503}},
		{http.MethodGet, "/{id}/publication-requests/{operationId}", "recover-server-publication", "Read a publication receipt",
			"Recovers the original result for the same actor, deployment and operation ID.", nil, publicationRequestView{}, []int{404, 503}},
	} {
		op := &huma.Operation{
			Method: item.method, Path: "/server-deployments" + item.suffix, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Deployment management"},
			Responses: map[string]*huma.Response{"200": {Description: "Deployment operation result", Content: content(item.output)}},
		}
		response := op.Responses["200"]
		if item.method == http.MethodGet && item.suffix == "" {
			record := response.Content["application/json"].Schema
			response.Content = map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "array", Items: record}}}
		}
		if item.suffix == "/{id}/reveal" {
			response.Headers = map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}}
		}
		for _, name := range []string{"id", "operationId"} {
			if strings.Contains(item.suffix, "{"+name+"}") {
				op.Parameters = append(op.Parameters, &huma.Param{Name: name, In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
			}
		}
		if item.method == http.MethodPut || item.suffix == "/{id}/validate" {
			op.Parameters = append(op.Parameters, &huma.Param{Name: "If-Match", In: "header", Required: true, Schema: &huma.Schema{Type: "string"}})
		}
		if item.input != nil {
			op.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		for _, status := range append([]int{400, 401, 403}, item.failures...) {
			op.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(op)
	}
}

func registerTopologyInventorySpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		path, id, name, description string
		model                       any
		saveFailures                []int
	}{
		{"/hosts", "host", "server", "Registers the server address and inventory labels.", domain.Host{}, nil},
		{"/core-instances", "core-instance", "core instance", "Associates a core with an existing server by hostId. Each core has its own ID and can own multiple listeners.", domain.CoreInstance{}, []int{409, 422}},
		{"/links", "endpoint-link", "endpoint link", "Associates two different existing listener IDs.", domain.Link{}, nil},
	} {
		record := content(item.model)
		list := map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "array", Items: record["application/json"].Schema}}}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut} {
			operation := &huma.Operation{
				Method: method, Path: item.path, Tags: []string{"Infrastructure inventory"},
				Responses: map[string]*huma.Response{"200": {Description: "Inventory result", Content: record}},
			}
			failures := []int{401, 403}
			if method == http.MethodGet {
				operation.OperationID, operation.Summary = "list-"+item.id+"s", "List "+item.name+"s"
				operation.Responses["200"].Content = list
				failures = append(failures, 500)
			} else {
				operation.OperationID, operation.Summary = "register-"+item.id, "Register a "+item.name
				operation.Description = item.description
				operation.RequestBody = &huma.RequestBody{Required: true, Content: record}
				failures = append(failures, 400, 404)
				failures = append(failures, item.saveFailures...)
			}
			if method == http.MethodPut {
				operation.Path += "/{id}"
				operation.OperationID, operation.Summary = "update-"+item.id, "Save a "+item.name
				operation.Description += " The path ID must match the record ID."
				operation.Parameters = []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
			}
			for _, status := range failures {
				operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
			}
			spec.AddOperation(operation)
		}
	}
	type coreNativeReveal struct {
		NativeOverride *domain.NativeServerOverride `json:"nativeOverride"`
	}
	revealOp := &huma.Operation{
		Method:      http.MethodGet,
		Path:        "/core-instances/{id}/reveal",
		OperationID: "reveal-core-instance-native",
		Summary:     "Reveal a core instance native configuration",
		Description: "Explicitly reveals editable NativeOverride JSON for one core instance with an audit event and no-store caching.",
		Tags:        []string{"Infrastructure inventory"},
		Parameters:  []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
		Responses: map[string]*huma.Response{
			"200": {Description: "Editable native override configuration", Content: content(coreNativeReveal{})},
		},
	}
	for _, status := range []int{401, 403, 404, 500} {
		revealOp.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
	}
	spec.AddOperation(revealOp)
}

func registerListenerInventorySpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	const path = "/managed-endpoints"
	type listenerSummary struct {
		ID            string         `json:"id"`
		InstanceID    string         `json:"instanceId"`
		Name          string         `json:"name"`
		Connection    map[string]any `json:"connection" doc:"Connection options with credentials omitted."`
		RevisionToken string         `json:"revisionToken"`
	}
	// Schema linking does not support an embedded type's promoted methods.
	type ListenerConfiguration domain.ManagedEndpoint
	type listenerReveal struct {
		ListenerConfiguration
		RevisionToken string `json:"revisionToken"`
	}
	summary := content(listenerSummary{})
	list := map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "array", Items: summary["application/json"].Schema}}}
	for _, item := range []struct {
		method, suffix, id, summary, description string
		input                                    any
		output                                   map[string]*huma.MediaType
		failures                                 []int
	}{
		{http.MethodGet, "", "list-listeners", "List registered listeners", "Returns redacted listener records.", nil, list, []int{500}},
		{http.MethodGet, "/{id}", "get-listener", "Read a registered listener", "Returns a redacted listener record and its revision.", nil, summary, []int{404}},
		{http.MethodGet, "/{id}/reveal", "reveal-listener", "Read an editable listener record", "Returns sensitive connection options. This access is audited.", nil, content(listenerReveal{}), []int{404, 503}},
		{http.MethodPost, "", "create-listener", "Register a listener on a core", "Use a unique listener ID and an existing core instance ID.", domain.ManagedEndpoint{}, summary, []int{409, 422}},
		{http.MethodPost, "/{id}/impact", "review-listener-update", "Review the impact of a listener change", "Use the current revision and submit the proposed listener record.", domain.ManagedEndpoint{}, content(endpointImpact{}), []int{404, 409}},
		{http.MethodPut, "/{id}", "update-listener", "Save a reviewed listener change", "Submit the same proposal and review token. Changes to the listener or its dependencies can invalidate the review.", domain.ManagedEndpoint{}, summary, []int{404, 409, 422}},
	} {
		response := &huma.Response{Description: "Listener inventory result", Content: item.output}
		operation := &huma.Operation{
			Method: item.method, Path: path + item.suffix, OperationID: item.id, Summary: item.summary, Description: item.description,
			Tags: []string{"Listener inventory"}, Responses: map[string]*huma.Response{"200": response},
		}
		if item.suffix != "" {
			operation.Parameters = []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
		}
		if item.suffix == "/{id}/reveal" {
			response.Headers = map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}}
		}
		if item.method == http.MethodPut || item.suffix == "/{id}/impact" {
			operation.Parameters = append(operation.Parameters, &huma.Param{Name: "If-Match", In: "header", Required: true, Schema: &huma.Schema{Type: "string"}})
		}
		if item.method == http.MethodPut {
			operation.Parameters = append(operation.Parameters, &huma.Param{Name: "X-Endpoint-Impact", In: "header", Required: true, Schema: &huma.Schema{Type: "string"}})
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		for _, status := range append([]int{400, 401, 403}, item.failures...) {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(operation)
	}
}

func registerRawCoreLogSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, path, id, summary string
		input, output             any
	}{
		{http.MethodGet, rawCoreLogsPath, "get-raw-core-logs", "Read retained core logs", nil, rawCoreLogView{}},
		{http.MethodGet, rawCoreLogSettingsPath, "get-raw-core-log-settings", "Read core log collection settings", nil, diagnostics.RawCoreSettings{}},
		{http.MethodPut, rawCoreLogSettingsPath, "update-raw-core-log-settings", "Set core log collection settings", rawCoreLogSettingsUpdate{}, diagnostics.RawCoreSettings{}},
	} {
		response := &huma.Response{Description: "Core logs or collection settings", Content: content(item.output),
			Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}}}
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id, Summary: item.summary, Tags: []string{"Core management"},
			Parameters: []*huma.Param{{Name: "instanceId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			Responses:  map[string]*huma.Response{"200": response},
		}
		for _, status := range []int{400, 401, 403, 404, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		if item.path == rawCoreLogsPath {
			operation.Parameters = append(operation.Parameters,
				&huma.Param{Name: "stream", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"stdout", "stderr"}}},
				&huma.Param{Name: "q", In: "query", Description: "Case-sensitive substring, at most 128 UTF-8 bytes.", Schema: &huma.Schema{Type: "string"}},
				&huma.Param{Name: "since", In: "query", Description: "Inclusive observation timestamp.", Schema: &huma.Schema{Type: "string", Format: "date-time"}},
				&huma.Param{Name: "format", In: "query", Description: "Omit for JSON, or select NDJSON download.", Schema: &huma.Schema{Type: "string", Enum: []any{"ndjson"}}},
			)
			response.Content["application/x-ndjson"] = &huma.MediaType{Schema: &huma.Schema{Type: "string", Description: "One raw core event per line."}}
			response.Headers["Content-Disposition"] = &huma.Param{Description: "Attachment filename for NDJSON downloads.", Schema: &huma.Schema{Type: "string"}}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
			operation.Responses["409"] = &huma.Response{Description: "Settings revision conflict", Content: content(problem)}
		}
		spec.AddOperation(operation)
	}
}

func registerCoreDiagnosticSpec(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	operation := &huma.Operation{
		Method: http.MethodGet, Path: coreDiagnosticAdminPath, OperationID: "get-core-diagnostics",
		Summary: "Read core diagnostic events", Tags: []string{"Core management"},
		Description: "Returns retained diagnostic events for the current enrollment and the collection state. Events contain diagnostic codes, not raw core logs.",
		Parameters:  []*huma.Param{{Name: "instanceId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
		Responses: map[string]*huma.Response{"200": {
			Description: "Core diagnostic history", Content: content(coreDiagnosticView{}),
			Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}},
		}},
	}
	for _, status := range []int{400, 401, 403, 404, 500} {
		operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
	}
	spec.AddOperation(operation)
}

func registerRouteDiagnosticSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	// The registry names schemas by Go type name. Keep fleet.Target independent.
	type diagnosticTarget diagnostics.Target
	spec.Components.Schemas.RegisterTypeAlias(reflect.TypeOf(diagnostics.Target{}), reflect.TypeOf(diagnosticTarget{}))

	for _, item := range []struct {
		method, path, id, summary, description string
		status                                 int
		input, output                          any
	}{
		{http.MethodGet, "/admin/diagnostic-paths", "list-diagnostic-paths", "List available diagnostic paths",
			"Returns managed paths eligible for diagnostics.", 200, nil, []diagnostics.AvailablePath{}},
		{http.MethodGet, "/admin/diagnostic-targets", "list-diagnostic-targets", "List diagnostic targets",
			"Returns saved targets and their allowed methods.", 200, nil, []diagnostics.Target{}},
		{http.MethodPost, "/admin/diagnostic-targets", "create-diagnostic-target", "Register a diagnostic target",
			"Accepts a public HTTPS URL without credentials, query parameters or fragments.", 201, diagnostics.Target{}, diagnostics.Target{}},
		{http.MethodGet, "/admin/diagnostic-jobs", "list-diagnostic-jobs", "List diagnostic jobs",
			"Returns recorded jobs and their latest results.", 200, nil, []diagnostics.Job{}},
		{http.MethodPost, "/admin/diagnostic-jobs", "create-diagnostic-job", "Queue a bounded diagnostic",
			"Selects a saved target and sets the transfer and time limits. Read the job to obtain its result.", 201, diagnostics.Request{}, diagnostics.Job{}},
		{http.MethodGet, "/admin/diagnostic-jobs/{jobId}", "get-diagnostic-job", "Read a diagnostic job",
			"Returns the current job status and any result.", 200, nil, diagnostics.Job{}},
		{http.MethodPost, "/admin/diagnostic-jobs/{jobId}/cancel", "cancel-diagnostic-job", "Cancel a diagnostic job",
			"Returns the job state after the cancellation request.", 200, nil, diagnostics.Job{}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Server diagnostics"},
			Responses: map[string]*huma.Response{strconv.Itoa(item.status): {
				Description: http.StatusText(item.status), Content: content(item.output),
			}},
		}
		if strings.Contains(item.path, "{jobId}") {
			operation.Parameters = []*huma.Param{{Name: "jobId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		for _, status := range []int{400, 401, 403, 404, 409, 500} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(operation)
	}
}

func registerServerCertificateSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	summary := content(serverCertificateSummary{})["application/json"].Schema
	list := &huma.Operation{
		Method: http.MethodGet, Path: serverCertificatesPath, OperationID: "list-server-certificates",
		Summary: "List platform TLS certificates", Tags: []string{"Certificates"},
		Description: "Returns certificate summaries for listener configuration. Private keys are never returned.",
		Responses: map[string]*huma.Response{"200": {
			Description: "Certificate summaries",
			Content:     map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "array", Items: summary}}},
			Headers:     map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}}},
		}},
	}
	upload := &huma.Operation{
		Method: http.MethodPost, Path: serverCertificatesPath, OperationID: "upload-server-certificate",
		Summary: "Upload a platform TLS certificate", Tags: []string{"Certificates"},
		Description: "Stores a matching PEM certificate and private key for reuse by listeners. Each PEM string is limited to 1 MiB. Returns the certificate summary.",
		RequestBody: &huma.RequestBody{Required: true, Content: content(serverCertificateMaterial{})},
		Responses: map[string]*huma.Response{
			"201": {Description: "Certificate saved", Content: content(serverCertificateSummary{})},
			"422": {Description: "Invalid or mismatched certificate and key", Content: content(problem)},
		},
	}
	for _, operation := range []*huma.Operation{list, upload} {
		for _, status := range []int{400, 401, 403} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(operation)
	}
}

func registerHostAgentSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, path, id, summary, description string
		input, output                          any
		status                                 int
	}{
		{http.MethodPost, hostAgentEnrollPath, "enroll-host-agent", "Issue a server Agent enrollment",
			"Replaces any previous server enrollment. The token is returned only by this write operation. Choose an expiry within one year.",
			hostAgentEnrollRequest{}, hostAgentEnrollResponse{}, 201},
		{http.MethodPost, hostAgentRevokePath, "revoke-host-agent", "Revoke a server Agent enrollment",
			"Revokes server Agent authority for the server and its bound cores.", nil, hostAgentRevokeResponse{}, 200},
		{http.MethodGet, hostAgentStatePath, "get-host-agent-state", "Read server Agent state",
			"Reports enrollment phase and the latest observation for the current enrollment when available.", nil, hostAgentStateResponse{}, 200},
	} {
		response := &huma.Response{Description: http.StatusText(item.status), Content: content(item.output)}
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Server Agent"},
			Responses: map[string]*huma.Response{strconv.Itoa(item.status): response},
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
			response.Headers = map[string]*huma.Param{
				"Cache-Control": {Schema: &huma.Schema{Type: "string", Enum: []any{"no-store"}}},
			}
		} else {
			operation.Parameters = []*huma.Param{{Name: "nodeId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
		}
		for _, status := range []int{400, 401, 403, 404, 409} {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		spec.AddOperation(operation)
	}
}

func registerNodeObservabilitySpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, suffix, id, summary, description string
		input, output                            any
		failures                                 []int
	}{
		{http.MethodGet, "", "get-node-observability", "Read server resource and provider usage",
			"Returns the latest resource sample, billing configuration and provider usage.", nil, observability.View{}, nil},
		{http.MethodGet, "/history", "get-node-resource-history", "Read server resource history",
			"Returns retained samples in the selected time window.", nil, observability.ResourceHistoryView{}, []int{503}},
		{http.MethodPut, "/config", "configure-node-observability", "Save server observation settings",
			"Use the latest configuration revision. Sets the observer, billed interfaces and provider configuration.", observability.Config{}, observability.View{}, []int{409, 500}},
		{http.MethodPost, "/baseline", "reconcile-node-provider-baseline", "Reconcile server provider usage",
			"Records a usage baseline with the report digest for the configured cycle.", observability.BaselineInput{}, observability.View{}, []int{409}},
		{http.MethodPost, "/provider-statement", "record-node-provider-statement", "Record server provider usage statement",
			"Records provider-reported usage for the configured cycle.", observability.StatementInput{}, observability.View{}, []int{409}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: nodeObservabilityPath + item.suffix, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Server observability"},
			Parameters: []*huma.Param{{Name: "nodeId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			Responses:  map[string]*huma.Response{"200": {Description: "Server observation data", Content: content(item.output)}},
		}
		for _, status := range append([]int{400, 401, 403, 404}, item.failures...) {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		if item.suffix == "/history" {
			operation.Parameters = append(operation.Parameters, &huma.Param{
				Name: "window", In: "query", Schema: &huma.Schema{Type: "string", Default: "24h", Enum: []any{"1h", "24h", "7d"}},
			})
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		spec.AddOperation(operation)
	}
}

func registerNetworkMonitorSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, path, id, summary, description string
		input                                  any
		status                                 int
		failures                               []int
	}{
		{http.MethodGet, networkMonitorPath, "get-network-monitor", "Read server connectivity monitor",
			"Returns the settings, current target, and retained observation history for the server.", nil, 200, nil},
		{http.MethodPut, networkMonitorPath, "update-network-monitor", "Save server connectivity monitoring",
			"Updates monitoring settings for the server. Use the current revision. Omit probes and probeCities to retain those selections.", networkMonitorUpdate{}, 200, []int{400, 409}},
		{http.MethodPost, networkMonitorPath + "/check", "queue-network-monitor-check", "Queue a connectivity check",
			"Queues a check for the saved server configuration. Poll the monitor for results. A queued response does not mean the target is reachable.", networkMonitorCheck{}, 202, []int{400, 409, 429}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Connectivity monitoring"},
			Parameters: []*huma.Param{{Name: "hostID", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
			Responses: map[string]*huma.Response{
				strconv.Itoa(item.status): {Description: http.StatusText(item.status), Content: content(networkMonitorView{})},
			},
		}
		for _, status := range append([]int{401, 403, 404, 500}, item.failures...) {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		if item.status == 202 {
			operation.Responses["429"].Headers = map[string]*huma.Param{
				"Retry-After": {Description: "Delay in seconds", Schema: &huma.Schema{Type: "integer"}},
			}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		spec.AddOperation(operation)
	}
}

func registerBackupSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, path, id, summary, description string
		input, output                          any
		failures                               []int
	}{
		{http.MethodGet, backupCapacityPath, "get-backup-capacity", "Read history capacity",
			"Returns bounded history counts against the configured backup limits.", nil, store.HistoryCapacity{}, []int{401, 403, 429, 500, 503}},
		{http.MethodPost, backupExportPath, "export-backup", "Download an encrypted backup",
			"Returns an age archive after backup creation completes. Keep the passphrase to decrypt the archive.", backupExportRequest{}, nil, []int{400, 401, 403, 429, 500, 503}},
		{http.MethodGet, backupSchedulePath, "get-backup-schedule", "Read backup schedule and progress",
			"Reports whether scheduled backups are configured and, when available, the settings and last attempt.", nil, backupScheduleView{}, []int{401, 403, 503}},
		{http.MethodPut, backupSchedulePath, "update-backup-schedule", "Save backup schedule settings",
			"Replaces the schedule settings. Omit paused or set it to false to enable the schedule. Set intervalMinutes to zero or omit it to use the worker interval.", backup.ScheduleSettings{}, backup.ScheduleSettings{}, []int{400, 401, 403, 409, 422, 503}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id,
			Summary: item.summary, Description: item.description, Tags: []string{"Backup management"},
			Responses: map[string]*huma.Response{},
		}
		if item.output != nil {
			operation.Responses["200"] = &huma.Response{Description: "OK", Content: content(item.output)}
		} else {
			operation.Responses["200"] = &huma.Response{
				Description: "Encrypted age archive",
				Headers: map[string]*huma.Param{
					"Content-Disposition": {Schema: &huma.Schema{Type: "string"}},
				},
				Content: map[string]*huma.MediaType{
					"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}},
				},
			}
		}
		for _, status := range item.failures {
			operation.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		spec.AddOperation(operation)
	}
}

func registerBackupRestoreSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	type restoredStore struct {
		Status    string `json:"status" enum:"restored"`
		Target    string `json:"target"`
		Activated bool   `json:"activated"`
		Message   string `json:"message"`
	}
	for _, restore := range []bool{false, true} {
		path, id, summary := backupPreviewPath, "preview-backup-restore", "Preview an encrypted backup"
		description := "Verifies the archive and returns its digest. The preview is valid for ten minutes for the same administrator."
		status, output := "200", any(backupPreviewView{})
		metadataDescription := `JSON text with no filename containing {"password":"<passphrase>"}.`
		metadata := &huma.Schema{
			Type: "object", Required: []string{"password"},
			Properties: map[string]*huma.Schema{"password": {Type: "string", WriteOnly: true}},
		}
		failures := []int{400, 401, 403, 413, 429, 500}
		if restore {
			path, id, summary = backupRestorePath, "restore-backup", "Restore a backup to a new store"
			description = "Submit the same archive with the digest from its preview and the confirmation phrase. The restored database is created separately. Activate it through service configuration."
			status, output = "201", restoredStore{}
			metadataDescription = `JSON text with no filename containing password, digest and confirmation. Set confirmation to RESTORE TO NEW STORE.`
			metadata.Required = append(metadata.Required, "digest", "confirmation")
			metadata.Properties["digest"] = &huma.Schema{Type: "string"}
			metadata.Properties["confirmation"] = &huma.Schema{Type: "string", Enum: []any{"RESTORE TO NEW STORE"}}
			failures = append(failures, 409, 503)
		}
		jsonUpload := &huma.Schema{Type: "object", Properties: map[string]*huma.Schema{
			"archive": {Type: "string", ContentEncoding: "base64", Description: "The canonical base64-encoded age archive, up to 16 MiB before encoding."},
		}, Required: append([]string{"archive"}, metadata.Required...)}
		for field, schema := range metadata.Properties {
			jsonUpload.Properties[field] = schema
		}
		operation := &huma.Operation{
			Method: http.MethodPost, Path: path, OperationID: id, Summary: summary,
			Description: description + " For multipart uploads, send metadata as a JSON text field first, followed by exactly one archive file.",
			Tags:        []string{"Backup management"},
			RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{
				"application/json": {Schema: jsonUpload},
				"multipart/form-data": {Schema: &huma.Schema{
					Type: "object", Required: []string{"metadata", "archive"},
					Properties: map[string]*huma.Schema{
						"metadata": {Type: "string", Description: metadataDescription},
						"archive":  {Type: "string", Format: "binary"},
					},
				}},
			}},
			Responses: map[string]*huma.Response{status: {Description: "Backup result", Content: content(output)}},
		}
		for _, failure := range failures {
			operation.Responses[strconv.Itoa(failure)] = &huma.Response{Description: http.StatusText(failure), Content: content(problem)}
		}
		if restore {
			operation.Responses["500"].Description = "Restore failed or publication may be uncertain. Inspect restoreOutcome when present before retrying."
			operation.Responses["503"].Description = "Restore stopped before publishing a new store."
			for _, code := range []string{"500", "503"} {
				operation.Responses[code].Content = content(struct {
					Detail    string `json:"detail"`
					Outcome   string `json:"restoreOutcome,omitempty" enum:"not_published,uncertain"`
					Reason    string `json:"restoreReason,omitempty"`
					Target    string `json:"target,omitempty"`
					Activated *bool  `json:"activated,omitempty"`
				}{})
			}
		}
		spec.AddOperation(operation)
	}
}

func registerCoreInstallSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	state := &huma.Operation{
		Method: http.MethodGet, Path: agentInstanceStatePath, OperationID: "get-agent-instance-state",
		Summary: "Read desired and observed core state", Tags: []string{"Core management"},
		Description: "Compare the desired generation with the reported generation. When a new task is pending, the response can still include the previous observation.",
		Parameters:  []*huma.Param{{Name: "instanceId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}},
		Responses: map[string]*huma.Response{
			"200": {Description: "Instance state and available observations", Content: content(agentInstanceStateView{})},
		},
	}
	// Huma reflects numeric Go types without the encoding/json string option.
	for _, item := range []struct {
		value  any
		fields []string
	}{
		{controlprotocol.Identity{}, []string{"generation"}},
		{controlprotocol.State{}, []string{"highestAccepted", "reportSequence"}},
	} {
		schema := spec.Components.Schemas.Schema(reflect.TypeOf(item.value), false, "")
		for _, field := range item.fields {
			schema.Properties[field] = &huma.Schema{Type: "string", Pattern: "^(0|[1-9][0-9]*)$"}
		}
	}
	for _, status := range []int{400, 401, 403, 404, 409, 500} {
		state.Responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: content(problem)}
	}
	spec.AddOperation(state)
}

func registerFleetSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	type fleetExecuteRequest struct {
		RequestID string `json:"requestId"`
		Stage     int    `json:"stage" required:"false" default:"0" minimum:"0" maximum:"19"`
	}
	type fleetRetryRequest struct {
		RequestID string   `json:"requestId"`
		TargetIDs []string `json:"targetIds" minItems:"1" maxItems:"100" uniqueItems:"true"`
	}
	type fleetProblem struct {
		Detail string      `json:"detail"`
		Code   string      `json:"code,omitempty"`
		Plan   *fleet.Plan `json:"plan,omitempty"`
	}
	for _, item := range []struct {
		method, path, id, summary, description, success string
		input, output                                   any
		failures                                        []int
	}{
		{http.MethodPost, fleetPreviewPath, "preview-fleet-batch", "Preview a fleet batch",
			"Review the target plan and its fingerprint before creating a batch. Targets are core instances; each target includes the instance's listeners.", "200",
			fleet.Input{}, fleet.Plan{}, []int{400, 409, 422}},
		{http.MethodPost, fleetBatchesPath, "create-fleet-batch", "Create a reviewed fleet batch",
			"Submit the preview fingerprint and policy lease. The batch is initially planned. Omit id and If-None-Match for a generated ID, or supply both an explicit id and If-None-Match: *. If the ID already exists, retrieve the batch by ID before deciding how to proceed.", "201",
			fleetBatchCreateRequest{}, fleet.Batch{}, []int{400, 404, 409, 412, 422}},
		{http.MethodGet, fleetBatchesPath, "list-fleet-batches", "List fleet batches",
			"Returns batches ordered by creation time, newest first.", "200", nil, []fleet.Batch{}, []int{400, 404, 409}},
		{http.MethodGet, fleetBatchPath, "get-fleet-batch", "Read a fleet batch",
			"Returns the reviewed plan and available evidence for each target's execution attempts.", "200", nil, fleet.Batch{}, []int{400, 404, 409}},
		{http.MethodPost, fleetExecutePath, "execute-fleet-stage", "Execute a reviewed fleet stage",
			"Queues the planned targets in a zero-based stage. Previous stages must have current successful results. Resend the same request ID and payload to resume the same operation. Read the returned target attempts for their current status.", "200",
			fleetExecuteRequest{}, fleet.Batch{}, []int{400, 404, 409}},
		{http.MethodPost, fleetRetryPath, "retry-fleet-targets", "Retry failed fleet targets",
			"Specify only targets with a known failed result. Reusing the same request ID and payload resumes the same operation. The updated batch reports the current attempt status for each target.", "200",
			fleetRetryRequest{}, fleet.Batch{}, []int{400, 404, 409}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id, Summary: item.summary,
			Description: item.description, Tags: []string{"Deployment management"},
			Responses: map[string]*huma.Response{item.success: {Description: "Fleet batch or plan", Content: content(item.output)}},
		}
		for _, code := range append([]int{401, 403}, item.failures...) {
			output := problem
			if item.id == "create-fleet-batch" {
				output = fleetProblem{}
			}
			operation.Responses[strconv.Itoa(code)] = &huma.Response{Description: http.StatusText(code), Content: content(output)}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		if strings.Contains(item.path, "{id}") {
			operation.Parameters = []*huma.Param{{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}}}
		}
		if item.id == "create-fleet-batch" {
			operation.Parameters = []*huma.Param{{Name: "If-None-Match", In: "header", Schema: &huma.Schema{Type: "string", Enum: []any{"*"}}}}
			schema := spec.Components.Schemas.Schema(reflect.TypeOf(item.input), false, "")
			// RawMessage distinguishes explicit null from an omitted ID during decoding.
			schema.Properties["id"] = &huma.Schema{Type: "string"}
		}
		spec.AddOperation(operation)
	}
}

func registerNotificationSpecs(spec *huma.OpenAPI, content func(any) map[string]*huma.MediaType, problem any) {
	for _, item := range []struct {
		method, path, id, summary, description string
		input, output                          any
		failures                               []int
	}{
		{http.MethodGet, notificationSettingsPath, "get-notification-settings", "Read notification settings",
			"Returns the settings revision and whether credentials are configured.", nil, notifications.SettingsView{}, nil},
		{http.MethodPut, notificationSettingsPath, "update-notification-settings", "Save notification settings",
			"Use the current revision. Omit credential fields to retain them or pass an empty value to clear them.", notifications.SettingsInput{}, notifications.SettingsView{}, []int{400, 404, 409}},
		{http.MethodGet, notificationOutboxPath, "list-notification-outbox", "Read notification delivery records",
			"Returns recent delivery records and their status.", nil, []notifications.OutboxItem{}, nil},
		{http.MethodPost, notificationTestPath, "test-notification-channel", "Test a configured notification channel",
			"For email and webhook, submit the expected settings revision from the reviewed settings. Inspect the returned delivery status for the outcome.", notificationTestRequest{}, notifications.OutboxItem{}, []int{400, 404, 409, 503}},
	} {
		operation := &huma.Operation{
			Method: item.method, Path: item.path, OperationID: item.id, Summary: item.summary,
			Description: item.description, Tags: []string{"Notification management"},
			Responses: map[string]*huma.Response{"200": {Description: "Notification result", Content: content(item.output)}},
		}
		for _, code := range append([]int{401, 403, 500}, item.failures...) {
			operation.Responses[strconv.Itoa(code)] = &huma.Response{Description: http.StatusText(code), Content: content(problem)}
		}
		if item.input != nil {
			operation.RequestBody = &huma.RequestBody{Required: true, Content: content(item.input)}
		}
		spec.AddOperation(operation)
	}
}
