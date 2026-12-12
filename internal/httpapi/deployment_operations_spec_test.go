package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAdminOperationsOpenAPI(t *testing.T) {
	_, srv := makeServer(t)
	url := srv.URL + "/api/openapi.json"
	if status, _, _ := req(t, http.DefaultClient, http.MethodGet, url, "", nil); status != 401 {
		t.Fatalf("unauthenticated OpenAPI returned %d", status)
	}
	status, _, raw := req(t, operatorClient(), http.MethodGet, url, "", nil)
	if status != 200 {
		t.Fatalf("operator OpenAPI returned %d", status)
	}
	type operation struct {
		Description string
		RequestBody *struct {
			Content map[string]struct {
				Schema struct {
					Ref string `json:"$ref"`
				}
			}
		}
		Responses  map[string]json.RawMessage
		Parameters []json.RawMessage
	}
	var spec struct {
		Paths map[string]struct {
			Get    *operation
			Put    *operation
			Post   *operation
			Delete *operation
		}
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage
				Required   []string
			}
		}
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	geoCatalog := spec.Paths["/admin/server-geodata/catalog"].Get
	if geoCatalog == nil || geoCatalog.Responses["200"] == nil || geoCatalog.Responses["401"] == nil || geoCatalog.Responses["403"] == nil {
		t.Fatal("Xray geodata catalog API must be documented as an administrator-only read")
	}
	sourceSnapshot := spec.Paths["/me/sources/{id}/snapshot/reveal"].Get
	if sourceSnapshot == nil || len(sourceSnapshot.Parameters) != 1 || sourceSnapshot.Responses["200"] == nil || sourceSnapshot.Responses["409"] == nil || sourceSnapshot.Responses["503"] == nil {
		t.Fatal("accepted source snapshot import API must document its path parameter, sensitive response, and failure cases")
	}
	deviceLimit := spec.Paths["/me/outputs/{id}/device-limit"].Put
	deviceList := spec.Paths["/me/outputs/{id}/devices"].Get
	deviceClear := spec.Paths["/me/outputs/{id}/devices"].Delete
	deviceRemove := spec.Paths["/me/outputs/{id}/devices/{deviceId}"].Delete
	if deviceLimit == nil || deviceLimit.RequestBody == nil || len(deviceLimit.Parameters) != 1 ||
		deviceLimit.Responses["409"] == nil || deviceLimit.Responses["422"] == nil || deviceLimit.Responses["503"] == nil ||
		deviceList == nil || len(deviceList.Parameters) != 1 || deviceList.Responses["200"] == nil || deviceList.Responses["503"] == nil ||
		deviceClear == nil || len(deviceClear.Parameters) != 1 || deviceClear.Responses["200"] == nil ||
		deviceRemove == nil || len(deviceRemove.Parameters) != 2 || deviceRemove.Responses["404"] == nil || deviceRemove.Responses["200"] == nil {
		t.Fatal("subscription device-limit and registration-management operations are incomplete")
	}
	outputList := spec.Paths["/me/outputs"].Get
	outputCreate := spec.Paths["/me/outputs"].Post
	outputPreview := spec.Paths["/me/outputs/preview"].Post
	outputAccess := spec.Paths["/me/outputs/{id}/access"].Get
	outputPublish := spec.Paths["/me/outputs/{id}/publish"].Post
	outputRotate := spec.Paths["/me/outputs/{id}/rotate"].Post
	outputRevoke := spec.Paths["/me/outputs/{id}/revoke"].Post
	outputUsage := spec.Paths["/me/output-usage"].Get
	fetchHistory := spec.Paths["/me/subscription-fetches"].Get
	fetchTracking := spec.Paths["/me/subscription-fetches/tracking"].Put
	if outputList == nil || outputList.Responses["200"] == nil ||
		outputPreview == nil || outputPreview.RequestBody == nil || outputPreview.Responses["200"] == nil ||
		outputCreate == nil || outputCreate.RequestBody == nil || outputCreate.Responses["201"] == nil ||
		outputAccess == nil || len(outputAccess.Parameters) != 1 || outputAccess.Responses["200"] == nil ||
		outputPublish == nil || outputPublish.Responses["409"] == nil ||
		outputRotate == nil || outputRotate.Responses["200"] == nil || outputRotate.Responses["409"] == nil ||
		outputRevoke == nil || outputRevoke.Responses["200"] == nil || outputRevoke.Responses["409"] == nil ||
		outputUsage == nil || outputUsage.Responses["200"] == nil || fetchHistory == nil || fetchHistory.Responses["200"] == nil ||
		fetchTracking == nil || fetchTracking.RequestBody == nil || fetchTracking.Responses["200"] == nil {
		t.Fatal("subscription preview, creation and lifecycle operations are incomplete")
	}
	if !strings.Contains(string(outputAccess.Responses["200"]), "no-store") ||
		!strings.Contains(string(outputCreate.Responses["201"]), "no-store") ||
		!strings.Contains(string(outputRotate.Responses["200"]), "no-store") {
		t.Fatal("responses containing subscription bearer links must document no-store handling")
	}
	if !strings.Contains(string(outputUsage.Responses["200"]), "no-store") ||
		!strings.Contains(string(fetchHistory.Responses["200"]), "no-store") ||
		!strings.Contains(string(fetchTracking.Responses["200"]), "no-store") {
		t.Fatal("subscription usage and fetch history must document their no-store response policy")
	}
	deviceLimitRequest := deviceLimit.RequestBody.Content["application/json"].Schema
	deviceLimitSchema := spec.Components.Schemas[strings.TrimPrefix(deviceLimitRequest.Ref, "#/components/schemas/")]
	if !strings.Contains(string(deviceLimitSchema.Properties["limit"]), `"minimum":0`) || !strings.Contains(string(deviceLimitSchema.Properties["limit"]), `"maximum":64`) {
		t.Fatal("subscription device limit must document its 0–64 bounds")
	}
	deviceListResponse := deviceList.Responses["200"]
	var deviceListResponseContent struct {
		Content map[string]struct {
			Schema struct {
				Ref string `json:"$ref"`
			} `json:"schema"`
		} `json:"content"`
	}
	if err := json.Unmarshal(deviceListResponse, &deviceListResponseContent); err != nil {
		t.Fatal(err)
	}
	deviceListSchema := spec.Components.Schemas[strings.TrimPrefix(deviceListResponseContent.Content["application/json"].Schema.Ref, "#/components/schemas/")]
	if deviceListSchema.Properties["deviceLimit"] == nil || deviceListSchema.Properties["devices"] == nil {
		t.Fatal("subscription device listing response schema is incomplete")
	}
	var deviceArray struct {
		Items struct {
			Ref string `json:"$ref"`
		} `json:"items"`
	}
	if err := json.Unmarshal(deviceListSchema.Properties["devices"], &deviceArray); err != nil || deviceArray.Items.Ref == "" {
		t.Fatal("subscription device listing must reference an item schema")
	}
	deviceViewSchema := spec.Components.Schemas[strings.TrimPrefix(deviceArray.Items.Ref, "#/components/schemas/")]
	if deviceViewSchema.Properties["id"] == nil || deviceViewSchema.Properties["lastSeen"] == nil || deviceViewSchema.Properties["fingerprint"] != nil {
		t.Fatal("subscription device listing must not expose stored fingerprints")
	}
	if !strings.Contains(string(deviceRemove.Parameters[1]), `"name":"deviceId"`) {
		t.Fatal("single-device removal must document the deviceId path parameter")
	}
	var snapshotResponse struct {
		Headers map[string]json.RawMessage `json:"headers"`
	}
	if err := json.Unmarshal(sourceSnapshot.Responses["200"], &snapshotResponse); err != nil || snapshotResponse.Headers["Cache-Control"] == nil {
		t.Fatal("accepted source snapshot response must document no-store handling")
	}
	var geoResponse struct {
		Content map[string]struct {
			Schema struct {
				Ref string `json:"$ref"`
			} `json:"schema"`
		} `json:"content"`
	}
	if err := json.Unmarshal(geoCatalog.Responses["200"], &geoResponse); err != nil {
		t.Fatal(err)
	}
	geoSchema := spec.Components.Schemas[strings.TrimPrefix(geoResponse.Content["application/json"].Schema.Ref, "#/components/schemas/")]
	if geoSchema.Properties["geoip"] == nil || geoSchema.Properties["geosite"] == nil || geoSchema.Properties["geositeAttributes"] == nil {
		t.Fatal("Xray geodata catalog response schema is incomplete")
	}
	settings := spec.Paths["/admin/notification-settings"]
	outbox := spec.Paths["/admin/notifications/outbox"].Get
	testNotification := spec.Paths["/admin/notifications/test"].Post
	if settings.Get == nil || settings.Put == nil || settings.Put.RequestBody == nil ||
		settings.Put.Responses["409"] == nil || outbox == nil || outbox.Responses["200"] == nil ||
		testNotification == nil || testNotification.RequestBody == nil || testNotification.Responses["503"] == nil {
		t.Fatal("incomplete notification management operations")
	}
	notificationRequest := settings.Put.RequestBody.Content["application/json"].Schema
	notificationSchema := spec.Components.Schemas[strings.TrimPrefix(notificationRequest.Ref, "#/components/schemas/")]
	for _, field := range []string{"smtpPassword", "webhookSecret"} {
		if !strings.Contains(string(notificationSchema.Properties[field]), `"writeOnly":true`) || slices.Contains(notificationSchema.Required, field) {
			t.Errorf("notification credential %s must be optional and write-only", field)
		}
	}

	targets := spec.Paths["/admin/diagnostic-targets"]
	jobs := spec.Paths["/admin/diagnostic-jobs"]
	cancelJob := spec.Paths["/admin/diagnostic-jobs/{jobId}/cancel"].Post
	if spec.Paths["/admin/diagnostic-paths"].Get == nil ||
		targets.Get == nil || targets.Post == nil || targets.Post.RequestBody == nil || targets.Post.Responses["201"] == nil ||
		jobs.Get == nil || jobs.Post == nil || jobs.Post.RequestBody == nil || jobs.Post.Responses["201"] == nil ||
		spec.Paths["/admin/diagnostic-jobs/{jobId}"].Get == nil || cancelJob == nil ||
		len(cancelJob.Parameters) != 1 || cancelJob.Responses["200"] == nil {
		t.Fatal("incomplete route diagnostic operations")
	}

	fleetCollection := spec.Paths["/admin/fleet-batches"]
	fleetPreview := spec.Paths["/admin/fleet-batches/preview"].Post
	fleetRead := spec.Paths["/admin/fleet-batches/{id}"].Get
	create := fleetCollection.Post
	if fleetPreview == nil || fleetPreview.RequestBody == nil ||
		fleetCollection.Get == nil || fleetRead == nil || fleetRead.Responses["404"] == nil ||
		create == nil || create.RequestBody == nil || create.Responses["201"] == nil ||
		create.Responses["409"] == nil || create.Responses["412"] == nil ||
		len(create.Parameters) != 1 || !strings.Contains(string(create.Parameters[0]), "If-None-Match") {
		t.Fatal("incomplete fleet preview, creation or recovery operations")
	}
	createRequest := create.RequestBody.Content["application/json"].Schema
	createSchema := spec.Components.Schemas[strings.TrimPrefix(createRequest.Ref, "#/components/schemas/")]
	if !slices.Contains(createSchema.Required, "expectedFingerprint") ||
		slices.Contains(createSchema.Required, "id") ||
		!strings.Contains(string(createSchema.Properties["id"]), `"type":"string"`) {
		t.Fatal("incorrect fleet creation request schema")
	}

	for _, action := range []string{"execute", "retry"} {
		op := spec.Paths["/admin/fleet-batches/{id}/"+action].Post
		if op == nil || op.RequestBody == nil || len(op.Parameters) != 1 ||
			op.Responses["200"] == nil || op.Responses["409"] == nil {
			t.Fatalf("incomplete fleet %s operation", action)
		}
		ref := op.RequestBody.Content["application/json"].Schema.Ref
		model := spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
		if !slices.Contains(model.Required, "requestId") ||
			(slices.Contains(model.Required, "targetIds") != (action == "retry")) ||
			(model.Properties["stage"] != nil) != (action == "execute") {
			t.Errorf("incorrect fleet %s request schema", action)
		}
	}

	capacity := spec.Paths["/admin/backups/capacity"].Get
	if capacity == nil || capacity.Responses["200"] == nil || capacity.Responses["429"] == nil || capacity.Responses["503"] == nil {
		t.Fatal("incomplete backup capacity operation")
	}
	export := spec.Paths["/admin/backups"].Post
	if export == nil || export.RequestBody == nil || export.Responses["503"] == nil ||
		!strings.Contains(string(export.Responses["200"]), `"application/octet-stream"`) ||
		!strings.Contains(string(export.Responses["200"]), `"Content-Disposition"`) {
		t.Fatal("incomplete encrypted backup export operation")
	}
	exportRequest := export.RequestBody.Content["application/json"].Schema
	exportSchema := spec.Components.Schemas[strings.TrimPrefix(exportRequest.Ref, "#/components/schemas/")]
	if !slices.Contains(exportSchema.Required, "password") {
		t.Fatal("backup export must require a passphrase")
	}

	preview := spec.Paths["/admin/backups/preview"].Post
	restore := spec.Paths["/admin/backups/restore"].Post
	if preview == nil || preview.Responses["200"] == nil || restore == nil ||
		restore.Responses["201"] == nil || restore.Responses["409"] == nil ||
		restore.Responses["503"] == nil {
		t.Fatal("incomplete backup restore operations")
	}
	for _, upload := range []*operation{preview, restore} {
		if upload.RequestBody == nil || len(upload.RequestBody.Content) != 2 {
			t.Fatal("missing backup upload formats")
		}
		for _, mediaType := range []string{"application/json", "multipart/form-data"} {
			if _, ok := upload.RequestBody.Content[mediaType]; !ok {
				t.Errorf("missing %s backup upload format", mediaType)
			}
		}
	}

	schedule := spec.Paths["/admin/backups/schedule"]
	if schedule.Get == nil || schedule.Get.Responses["200"] == nil || schedule.Get.Responses["503"] == nil ||
		schedule.Put == nil || schedule.Put.RequestBody == nil || schedule.Put.Responses["200"] == nil ||
		schedule.Put.Responses["409"] == nil || schedule.Put.Responses["422"] == nil {
		t.Fatal("incomplete backup schedule operations")
	}
	scheduleRequest := schedule.Put.RequestBody.Content["application/json"].Schema
	scheduleSchema := spec.Components.Schemas[strings.TrimPrefix(scheduleRequest.Ref, "#/components/schemas/")]
	for _, field := range []string{"paused", "intervalMinutes"} {
		if scheduleSchema.Properties[field] == nil || slices.Contains(scheduleSchema.Required, field) {
			t.Errorf("backup schedule update must describe optional field %s", field)
		}
	}

	const rawLogsPath = "/admin/instances/{instanceId}/core-logs"
	rawLogs := spec.Paths[rawLogsPath].Get
	rawLogSettings := spec.Paths[rawLogsPath+"/settings"]
	if rawLogs == nil || len(rawLogs.Parameters) != 5 ||
		!strings.Contains(string(rawLogs.Responses["200"]), "application/x-ndjson") ||
		!strings.Contains(string(rawLogs.Responses["200"]), "no-store") ||
		rawLogSettings.Get == nil || rawLogSettings.Put == nil ||
		rawLogSettings.Put.RequestBody == nil || rawLogSettings.Put.Responses["409"] == nil {
		t.Fatal("incomplete raw core log operations")
	}
	rawLogInput := rawLogSettings.Put.RequestBody.Content["application/json"].Schema
	rawLogSchema := spec.Components.Schemas[strings.TrimPrefix(rawLogInput.Ref, "#/components/schemas/")]
	if !strings.Contains(string(rawLogSchema.Properties["retentionSeconds"]), "604800") ||
		rawLogSchema.Properties["expectedRevision"] == nil {
		t.Fatal("raw core log settings must describe retention and revision")
	}

	rawLogView := spec.Components.Schemas["RawCoreLogView"]
	for _, field := range []string{"instanceId", "enabled", "retentionSeconds", "revision", "events"} {
		if rawLogView.Properties[field] == nil {
			t.Errorf("raw core log response is missing %s", field)
		}
	}

	coreDiagnostics := spec.Paths["/admin/instances/{instanceId}/core-diagnostics"].Get
	if coreDiagnostics == nil || coreDiagnostics.Responses["404"] == nil ||
		!strings.Contains(string(coreDiagnostics.Responses["200"]), "CoreDiagnosticView") ||
		!strings.Contains(string(coreDiagnostics.Responses["200"]), "no-store") {
		t.Fatal("incomplete core diagnostic operation")
	}
	coreDiagnosticSchema := spec.Components.Schemas["CoreDiagnosticView"]
	if !strings.Contains(string(coreDiagnosticSchema.Properties["collectionState"]), "not_reported") ||
		coreDiagnosticSchema.Properties["events"] == nil || coreDiagnosticSchema.Properties["lastReceivedAt"] == nil {
		t.Fatal("core diagnostic schema must describe collection state, events and timestamp")
	}

	for _, path := range []string{"/hosts", "/core-instances", "/links"} {
		records := spec.Paths[path]
		update := spec.Paths[path+"/{id}"].Put
		if records.Get == nil || !strings.Contains(string(records.Get.Responses["200"]), `"type":"array"`) ||
			records.Post == nil || records.Post.RequestBody == nil ||
			update == nil || update.RequestBody == nil || len(update.Parameters) != 1 || update.Responses["400"] == nil {
			t.Errorf("incomplete topology inventory operations for %s", path)
		}
	}
	core := spec.Paths["/core-instances"].Post
	if core == nil || core.Responses["422"] == nil ||
		!slices.Contains(spec.Components.Schemas["CoreInstance"].Required, "hostId") {
		t.Fatal("core registration must require a server ID and describe settings validation")
	}

	const deploymentPath = "/server-deployments"
	deploymentList := spec.Paths[deploymentPath].Get
	deploymentDetail := spec.Paths[deploymentPath+"/{id}"].Get
	deploymentReveal := spec.Paths[deploymentPath+"/{id}/reveal"].Get
	if deploymentList == nil || !strings.Contains(string(deploymentList.Responses["200"]), `"type":"array"`) ||
		deploymentDetail == nil || !strings.Contains(string(deploymentDetail.Responses["200"]), "DeploymentSummary") ||
		deploymentReveal == nil || deploymentReveal.Responses["503"] == nil ||
		!strings.Contains(string(deploymentReveal.Responses["200"]), "DeploymentReveal") ||
		!strings.Contains(string(deploymentReveal.Responses["200"]), "no-store") {
		t.Fatal("deployment reads must distinguish the redacted list and details from audited reveal")
	}
	draftCreate := spec.Paths[deploymentPath].Post
	draftUpdate := spec.Paths[deploymentPath+"/{id}"].Put
	validate := spec.Paths[deploymentPath+"/{id}/validate"].Post
	publish := spec.Paths[deploymentPath+"/{id}/publish"].Post
	receipt := spec.Paths[deploymentPath+"/{id}/publication-requests/{operationId}"].Get
	if draftCreate == nil || draftCreate.RequestBody == nil || draftUpdate == nil ||
		len(draftUpdate.Parameters) != 2 || validate == nil || len(validate.Parameters) != 2 ||
		validate.RequestBody != nil || validate.Responses["422"] == nil ||
		publish == nil || publish.RequestBody == nil || publish.Responses["409"] == nil ||
		receipt == nil || len(receipt.Parameters) != 2 || receipt.Responses["404"] == nil {
		t.Fatal("incomplete deployment draft and publication operations")
	}
	publishInput := publish.RequestBody.Content["application/json"].Schema
	publishSchema := spec.Components.Schemas[strings.TrimPrefix(publishInput.Ref, "#/components/schemas/")]
	for _, field := range []string{"operationId", "leaseSeconds", "accessAllowed", "quotaCertain", "expectedFingerprint"} {
		if !slices.Contains(publishSchema.Required, field) {
			t.Errorf("publication requires %s", field)
		}
	}

	const listenersPath = "/managed-endpoints"
	listeners := spec.Paths[listenersPath]
	listener := spec.Paths[listenersPath+"/{id}"]
	impact := spec.Paths[listenersPath+"/{id}/impact"].Post
	reveal := spec.Paths[listenersPath+"/{id}/reveal"].Get
	if listeners.Get == nil || listeners.Post == nil || listeners.Post.RequestBody == nil ||
		listener.Get == nil || listener.Put == nil || listener.Put.RequestBody == nil ||
		listener.Put.Responses["409"] == nil || impact == nil || impact.RequestBody == nil ||
		reveal == nil || !strings.Contains(string(reveal.Responses["200"]), "no-store") {
		t.Fatal("incomplete listener inventory operations")
	}
	if len(listener.Put.Parameters) != 3 ||
		!strings.Contains(string(listener.Put.Parameters[1]), `"name":"If-Match"`) ||
		!strings.Contains(string(listener.Put.Parameters[2]), `"name":"X-Endpoint-Impact"`) ||
		len(impact.Parameters) != 2 || !strings.Contains(string(impact.Parameters[1]), `"name":"If-Match"`) {
		t.Fatal("listener updates and impact reviews must describe the revision and review headers")
	}
	if !strings.Contains(string(listener.Get.Responses["200"]), "ListenerSummary") ||
		!strings.Contains(string(reveal.Responses["200"]), "ListenerReveal") {
		t.Fatal("listener summary and reveal must have separate response schemas")
	}

	listenerRevealSchema := spec.Components.Schemas["ListenerReveal"]
	for _, field := range []string{"id", "instanceId", "connection", "revisionToken"} {
		if listenerRevealSchema.Properties[field] == nil {
			t.Errorf("listener reveal response is missing %s", field)
		}
	}

	certificates := spec.Paths["/server-tls-certificates"]
	if certificates.Get == nil || !strings.Contains(string(certificates.Get.Responses["200"]), `"type":"array"`) ||
		certificates.Post == nil || certificates.Post.RequestBody == nil ||
		certificates.Post.Responses["201"] == nil || certificates.Post.Responses["422"] == nil {
		t.Fatal("incomplete TLS certificate operations")
	}
	certificateInput := certificates.Post.RequestBody.Content["application/json"].Schema
	certificateSchema := spec.Components.Schemas[strings.TrimPrefix(certificateInput.Ref, "#/components/schemas/")]
	if !slices.Contains(certificateSchema.Required, "certificatePem") ||
		!slices.Contains(certificateSchema.Required, "privateKeyPem") ||
		!strings.Contains(string(certificateSchema.Properties["privateKeyPem"]), `"writeOnly":true`) {
		t.Fatal("TLS upload must require a write-only private key")
	}
	summarySchema := spec.Components.Schemas["ServerCertificateSummary"]
	if summarySchema.Properties["id"] == nil || summarySchema.Properties["privateKeyPem"] != nil {
		t.Fatal("TLS summary must contain an ID and omit the private key")
	}

	enroll := spec.Paths["/agent/hosts/enrollments"].Post
	revoke := spec.Paths["/agent/hosts/{nodeId}/revoke"].Post
	agentState := spec.Paths["/agent/hosts/{nodeId}/state"].Get
	if enroll == nil || enroll.RequestBody == nil || !strings.Contains(string(enroll.Responses["201"]), "no-store") ||
		revoke == nil || revoke.RequestBody != nil || revoke.Responses["200"] == nil ||
		agentState == nil || agentState.Responses["200"] == nil || agentState.Responses["403"] == nil {
		t.Fatal("incomplete server Agent operations")
	}
	for _, op := range []*operation{revoke, agentState} {
		if len(op.Parameters) != 1 || !strings.Contains(string(op.Parameters[0]), `"name":"nodeId"`) {
			t.Fatal("missing Agent server ID path parameter")
		}
	}
	enrollInput := enroll.RequestBody.Content["application/json"].Schema
	enrollSchema := spec.Components.Schemas[strings.TrimPrefix(enrollInput.Ref, "#/components/schemas/")]
	for _, field := range []string{"nodeId", "expiresAt"} {
		if !slices.Contains(enrollSchema.Required, field) {
			t.Errorf("Agent enrollment must require %s", field)
		}
	}

	const observationPath = "/admin/nodes/{nodeId}/observability"
	overview := spec.Paths[observationPath].Get
	history := spec.Paths[observationPath+"/history"].Get
	config := spec.Paths[observationPath+"/config"].Put
	baseline := spec.Paths[observationPath+"/baseline"].Post
	statement := spec.Paths[observationPath+"/provider-statement"].Post
	if overview == nil || overview.Responses["200"] == nil ||
		history == nil || len(history.Parameters) != 2 || history.Responses["503"] == nil ||
		!strings.Contains(string(history.Parameters[1]), `"enum":["1h","24h","7d"]`) ||
		!strings.Contains(string(history.Parameters[1]), `"default":"24h"`) {
		t.Fatal("incomplete server resource observations")
	}
	for _, op := range []*operation{config, baseline, statement} {
		if op == nil || op.RequestBody == nil || op.Responses["409"] == nil || op.Responses["200"] == nil {
			t.Fatal("incomplete server observation settings and usage operations")
		}
	}

	const monitorPath = "/admin/hosts/{hostID}/network-monitor"
	monitor := spec.Paths[monitorPath]
	queue := spec.Paths[monitorPath+"/check"].Post
	if monitor.Get == nil || monitor.Get.Responses["200"] == nil || monitor.Get.Responses["403"] == nil ||
		monitor.Put == nil || monitor.Put.RequestBody == nil || monitor.Put.Responses["409"] == nil ||
		queue == nil || queue.RequestBody == nil || queue.Responses["202"] == nil ||
		queue.Responses["409"] == nil || !strings.Contains(string(queue.Responses["429"]), "Retry-After") {
		t.Fatal("incomplete server connectivity monitor operations")
	}
	for _, op := range []*operation{monitor.Get, monitor.Put, queue} {
		if len(op.Parameters) != 1 || !strings.Contains(string(op.Parameters[0]), `"name":"hostID"`) {
			t.Fatal("missing monitor host ID path parameter")
		}
	}
	monitorInput := monitor.Put.RequestBody.Content["application/json"].Schema
	monitorSchema := spec.Components.Schemas[strings.TrimPrefix(monitorInput.Ref, "#/components/schemas/")]
	for _, field := range []string{"protocol", "intervalMinutes", "port"} {
		if monitorSchema.Properties[field] == nil || !slices.Contains(monitorSchema.Required, field) {
			t.Errorf("monitor update requires %s", field)
		}
	}
	for _, field := range []string{"probes", "probeCities", "expectedRevision", "monitorIp"} {
		if monitorSchema.Properties[field] == nil || slices.Contains(monitorSchema.Required, field) {
			t.Errorf("monitor update must describe optional field %s", field)
		}
	}

	metadata := spec.Paths["/admin/ip-metadata"].Get
	refreshMetadata := spec.Paths["/admin/ip-metadata/refresh"].Post
	if metadata == nil || metadata.Responses["200"] == nil ||
		refreshMetadata == nil || refreshMetadata.RequestBody != nil ||
		refreshMetadata.Responses["202"] == nil || refreshMetadata.Responses["409"] == nil {
		t.Fatal("incomplete IP metadata management operations")
	}
	for _, item := range []struct {
		body   json.RawMessage
		fields []string
	}{
		{metadata.Responses["200"], []string{"available", "sources", "refreshAvailable", "refresh"}},
		{refreshMetadata.Responses["202"], []string{"status"}},
	} {
		var response struct {
			Content map[string]struct {
				Schema struct {
					Ref string `json:"$ref"`
				}
			}
		}
		if err := json.Unmarshal(item.body, &response); err != nil {
			t.Fatal(err)
		}
		ref := response.Content["application/json"].Schema.Ref
		schema := spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
		for _, field := range item.fields {
			if schema.Properties[field] == nil {
				t.Errorf("%s must describe %s", ref, field)
			}
		}
	}

	delivery := spec.Paths["/admin/subscription-delivery"]
	if delivery.Get == nil || delivery.Get.Responses["200"] == nil ||
		delivery.Put == nil || delivery.Put.RequestBody == nil ||
		delivery.Put.Responses["200"] == nil || delivery.Put.Responses["400"] == nil || delivery.Put.Responses["409"] == nil {
		t.Fatal("incomplete subscription delivery operations")
	}
	deliveryRequest := delivery.Put.RequestBody.Content["application/json"].Schema
	deliverySchema := spec.Components.Schemas[strings.TrimPrefix(deliveryRequest.Ref, "#/components/schemas/")]
	for _, field := range []string{"revision", "detectClientFormat", "refreshHours", "builtInProfilePage", "rawLinksClientPattern", "xrayClientPattern", "responseHeaders", "gzipCompression"} {
		if deliverySchema.Properties[field] == nil || slices.Contains(deliverySchema.Required, field) {
			t.Errorf("subscription delivery update must describe optional field %s", field)
		}
	}
	template := spec.Paths["/admin/subscription-origin"]
	check := spec.Paths["/admin/subscription-origin/verify"].Post
	if template.Get == nil || template.Get.Responses["200"] == nil ||
		template.Put == nil || template.Put.RequestBody == nil || template.Put.Responses["409"] == nil ||
		check == nil || check.RequestBody == nil || check.Responses["422"] == nil {
		t.Fatal("incomplete subscription link template operations")
	}
	templateRequest := template.Put.RequestBody.Content["application/json"].Schema
	templateSchema := spec.Components.Schemas[strings.TrimPrefix(templateRequest.Ref, "#/components/schemas/")]
	for _, field := range []string{"linkTemplate", "applyImmediately", "expectedRevision"} {
		if templateSchema.Properties[field] == nil {
			t.Errorf("subscription link template update missing %s", field)
		}
	}

	type schemaRef struct {
		Ref                  string     `json:"$ref"`
		AdditionalProperties *schemaRef `json:"additionalProperties"`
	}
	property := func(raw json.RawMessage) schemaRef {
		t.Helper()
		var field schemaRef
		if err := json.Unmarshal(raw, &field); err != nil {
			t.Fatalf("invalid copy operation field: %v", err)
		}
		return field
	}
	properties := func(ref string) map[string]json.RawMessage {
		return spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")].Properties
	}
	instanceState := spec.Paths["/agent/instances/{instanceId}/state"].Get
	if instanceState == nil || len(instanceState.Parameters) != 1 || instanceState.Responses["200"] == nil {
		t.Fatal("missing instance state operation")
	}
	var stateResponse struct {
		Content map[string]struct{ Schema schemaRef }
	}
	if err := json.Unmarshal(instanceState.Responses["200"], &stateResponse); err != nil {
		t.Fatal(err)
	}
	view := properties(stateResponse.Content["application/json"].Schema.Ref)
	stateFields := properties(property(view["state"]).Ref)
	identityFields := properties(property(view["desired"]).Ref)
	for name, field := range map[string]json.RawMessage{
		"generation":      identityFields["generation"],
		"highestAccepted": stateFields["highestAccepted"],
		"reportSequence":  stateFields["reportSequence"],
	} {
		var wireType struct{ Type string }
		if err := json.Unmarshal(field, &wireType); err != nil || wireType.Type != "string" {
			t.Errorf("%s must be documented as a decimal string: %s", name, field)
		}
	}
	if stateFields["errorDetail"] == nil {
		t.Error("instance state schema omits the reported Agent error")
	}
	for _, path := range []string{"/published-routes", "/published-routes/{id}/resolve"} {
		routeRead := spec.Paths[path].Get
		if routeRead == nil || routeRead.RequestBody != nil ||
			!strings.Contains(string(routeRead.Responses["200"]), "PublishedRouteView") {
			t.Fatalf("missing published route read contract for %s", path)
		}
	}
	routeUpdate := spec.Paths["/published-routes/{id}"].Put
	for _, write := range []*operation{spec.Paths["/published-routes/preview"].Post, spec.Paths["/published-routes"].Post, routeUpdate} {
		if write == nil || write.RequestBody == nil || write.Responses["200"] == nil ||
			write.Responses["409"] == nil || write.Responses["422"] == nil {
			t.Fatal("incomplete published route write contract")
		}
		requestFields := properties(write.RequestBody.Content["application/json"].Schema.Ref)
		if requestFields["endpointIds"] == nil || requestFields["hops"] == nil {
			t.Fatal("published route write must describe both path forms")
		}
	}
	if len(routeUpdate.Parameters) != 2 || !strings.Contains(string(routeUpdate.Parameters[1]), `"name":"If-Match"`) ||
		!strings.Contains(string(routeUpdate.Parameters[1]), `"required":true`) {
		t.Fatal("published route update must require the read revision")
	}

	for _, suffix := range []string{"/preview", ""} {
		selection := spec.Paths["/published-routes/{id}/path-selection"+suffix].Post
		if selection == nil || selection.RequestBody == nil || len(selection.Parameters) != 1 ||
			!strings.Contains(string(selection.Responses["200"]), "PathSelectionReview") ||
			!strings.Contains(string(selection.Responses["409"]), "RouteChangeProblem") {
			t.Fatalf("incomplete path selection contract for %q", suffix)
		}
		ref := selection.RequestBody.Content["application/json"].Schema.Ref
		fields := properties(ref)
		request := spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
		if fields["hops"] == nil || fields["expectedRouteRevision"] == nil ||
			slices.Contains(request.Required, "reviewToken") != (suffix == "") {
			t.Fatalf("incorrect path selection input for %q", suffix)
		}
	}

	for _, item := range []struct{ suffix, result string }{
		{"/retarget/preview", "ExitChangeReview"},
		{"/retarget", "ExitChangeResult"},
	} {
		retarget := spec.Paths["/published-routes/{id}"+item.suffix].Post
		if retarget == nil || retarget.RequestBody == nil ||
			!strings.Contains(string(retarget.Responses["200"]), item.result) ||
			!strings.Contains(string(retarget.Responses["409"]), "RouteChangeProblem") {
			t.Fatalf("incomplete retarget contract for %s", item.suffix)
		}
		ref := retarget.RequestBody.Content["application/json"].Schema.Ref
		schema := spec.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
		if !strings.Contains(string(schema.Properties["tls"]), `"writeOnly":true`) ||
			!slices.Contains(schema.Required, "expectedDeploymentRevision") {
			t.Fatalf("retarget input missing TLS protection or revision for %s", item.suffix)
		}
		for _, field := range []string{"reviewToken", "operationId"} {
			if slices.Contains(schema.Required, field) != (item.suffix == "/retarget") {
				t.Errorf("unexpected %s requirement for %s", field, item.suffix)
			}
		}
	}

	routeFields := properties("#/components/schemas/PublishedRouteView")
	for _, field := range []string{"savedPath", "effective", "status", "pendingChanges", "revisionToken"} {
		if routeFields[field] == nil {
			t.Errorf("published route schema omits %s", field)
		}
	}
	if !strings.Contains(string(routeFields["effective"]), `"type":"null"`) ||
		!strings.Contains(string(routeFields["effective"]), "EffectivePublishedRouteView") {
		t.Error("effective path must allow a confirmed snapshot or null")
	}

	for _, kind := range []string{"service", "group", "entitlement"} {
		context := spec.Paths["/access-policy/edit-context/"+kind+"/{id}"].Get
		if context == nil || !strings.Contains(string(context.Responses["200"]), "no-store") {
			t.Fatalf("policy edit context contract missing for %s", kind)
		}
	}
	if !strings.Contains(string(properties("#/components/schemas/PolicyEditContext")["record"]), `"type":"null"`) {
		t.Fatal("policy edit context must support an absent stored record")
	}
	if preview := spec.Paths["/access-policy/preview"].Post; preview == nil || preview.Responses["428"] == nil || preview.Responses["409"] == nil {
		t.Fatal("policy preview must document precondition failures")
	}
	if apply := spec.Paths["/access-policy/apply"].Post; apply == nil || apply.RequestBody == nil ||
		properties(apply.RequestBody.Content["application/json"].Schema.Ref)["revision"] == nil {
		t.Fatal("policy apply must document the reviewed revision")
	}

	for path, schemaName := range map[string]string{
		"/users/{id}/effective-policy": "EffectivePolicy",
		"/users/{id}/admission-status": "AdmissionStatus",
	} {
		read := spec.Paths[path].Get
		if read == nil || len(read.Parameters) != 1 || read.Responses["403"] == nil ||
			!strings.Contains(string(read.Responses["200"]), "no-store") ||
			!strings.Contains(string(read.Responses["200"]), schemaName) {
			t.Errorf("incomplete user access state contract for %s", path)
		}
	}

	listEntries := spec.Paths["/users/{id}/entries"].Get
	if listEntries == nil || listEntries.RequestBody != nil || len(listEntries.Parameters) != 1 ||
		!strings.Contains(string(listEntries.Responses["200"]), "PlatformEntrySummary") {
		t.Fatal("incomplete user entry list operation")
	}
	entryFields := properties("#/components/schemas/PlatformEntrySummary")
	for _, field := range []string{"id", "status", "revoked", "credentialVersion", "deploymentId"} {
		if entryFields[field] == nil {
			t.Errorf("entry list schema omits %s", field)
		}
	}
	if entryFields["connection"] != nil || entryFields["credential"] != nil {
		t.Fatal("entry list schema describes private connection parameters")
	}

	entryReveal := spec.Paths["/users/{id}/entries/{entryId}/reveal"].Get
	if entryReveal == nil || entryReveal.RequestBody != nil || len(entryReveal.Parameters) != 2 ||
		entryReveal.Responses["404"] == nil || entryReveal.Responses["409"] == nil || entryReveal.Responses["503"] == nil ||
		!strings.Contains(string(entryReveal.Responses["200"]), "no-store") ||
		!strings.Contains(string(entryReveal.Responses["200"]), "PublicEntryGrant") {
		t.Fatal("incomplete credential reveal operation")
	}
	if properties("#/components/schemas/PublicEntryGrant")["connection"] == nil {
		t.Fatal("reveal schema omits connection parameters")
	}

	entryRevoke := spec.Paths["/users/{id}/entries/{entryId}"].Delete
	if entryRevoke == nil || entryRevoke.RequestBody != nil || len(entryRevoke.Parameters) != 2 ||
		entryRevoke.Responses["200"] == nil || entryRevoke.Responses["404"] == nil || entryRevoke.Responses["409"] == nil {
		t.Fatal("incomplete single entry revocation operation")
	}
	for i, want := range []string{"id", "entryId"} {
		var parameter struct {
			Name, In string
			Required bool
		}
		if err := json.Unmarshal(entryRevoke.Parameters[i], &parameter); err != nil ||
			parameter.Name != want || parameter.In != "path" || !parameter.Required {
			t.Errorf("invalid revocation path parameter %s", want)
		}
	}
	revocationFields := properties("#/components/schemas/EntryRevocationResponse")
	for _, field := range []string{"ok", "status", "deploymentRequired"} {
		if revocationFields[field] == nil {
			t.Errorf("revocation response omits %s", field)
		}
	}

	copyOperation := spec.Paths["/server-deployments/{id}/copy"].Post
	if copyOperation == nil || copyOperation.RequestBody == nil {
		t.Fatal("missing deployment copy operation")
	}
	copyRequest := properties(copyOperation.RequestBody.Content["application/json"].Schema.Ref)
	target := properties(property(copyRequest["target"]).Ref)
	if target["listenerInterfaces"] == nil {
		t.Fatal("copy target schema omits listener interfaces")
	}
	upstreams := property(target["upstreams"]).AdditionalProperties
	if upstreams == nil {
		t.Fatal("copy target schema omits per-listener upstreams")
	}
	connectors := property(properties(upstreams.Ref)["connectors"]).AdditionalProperties
	if connectors == nil {
		t.Fatal("copy target schema omits keyed connectors")
	}
	connector := properties(connectors.Ref)
	for _, field := range []string{"host", "port", "bindInterface", "sourceAddress"} {
		if connector[field] == nil {
			t.Errorf("deployment copy connector schema omits %s", field)
		}
	}

	for _, item := range []struct {
		path, success string
		fields        []string
	}{
		{"/server-deployments/{id}/copy", "201", []string{"id", "revisionToken", "target"}},
		{"/published-routes/{id}/principals", "201", []string{"accountId", "credentialVersion", "credential", "entryId"}},
		{"/published-routes/{id}/principals/batch", "201", []string{"accountIds", "requestId", "routeIds"}},
		{"/published-routes/{id}/principals/revoke-batch", "200", []string{"entries"}},
		{"/users/batch-quota", "200", []string{"userIds", "quotaBytes"}},
		{"/users/batch-enabled", "200", []string{"userIds", "enabled"}},
		{"/users/batch-expiry", "200", []string{"userIds", "expiresAt"}},
		{"/users/batch-service-pause", "200", []string{"userIds", "paused"}},
		{"/users/batch-service", "200", []string{"userIds", "serviceId"}},
		{"/users/batch-limit-override", "200", []string{"userIds", "field"}},
		{"/users/batch-reset", "200", []string{"userIds", "operationId", "reason"}},
	} {
		path := spec.Paths[item.path]
		if path.Post == nil || path.Post.RequestBody == nil ||
			path.Post.Responses[item.success] == nil || path.Post.Responses["409"] == nil {
			t.Fatalf("incomplete operation: %s", item.path)
		}
		if item.path == "/users/batch-service" {
			if !strings.Contains(path.Post.Description, "Users without an authorization receive one starting now") ||
				!strings.Contains(path.Post.Description, "prior usage history is preserved") {
				t.Errorf("batch service operation description does not document first-time assignment and history preservation: %q", path.Post.Description)
			}
		}
		request := path.Post.RequestBody.Content["application/json"].Schema
		schema, ok := spec.Components.Schemas[strings.TrimPrefix(request.Ref, "#/components/schemas/")]
		if !ok {
			t.Fatalf("missing request schema: %s", strings.TrimSpace(request.Ref))
		}
		if item.path == "/published-routes/{id}/principals" {
			for _, field := range []string{"accountId", "credentialVersion"} {
				if !slices.Contains(schema.Required, field) {
					t.Errorf("single entry request must require %s", field)
				}
			}
			if slices.Contains(schema.Required, "entryId") || slices.Contains(schema.Required, "credential") ||
				!strings.Contains(string(schema.Properties["credential"]), `"writeOnly":true`) {
				t.Error("single entry request must allow generated credentials and an omitted entry ID")
			}
			var response struct {
				Content map[string]struct {
					Schema struct {
						Ref string `json:"$ref"`
					}
				}
			}
			if err := json.Unmarshal(path.Post.Responses["201"], &response); err != nil {
				t.Fatal(err)
			}
			fields := properties(response.Content["application/json"].Schema.Ref)
			for _, field := range []string{"entryId", "accountId", "routeId", "subjectId", "credentialVersion", "status"} {
				if fields[field] == nil {
					t.Errorf("single entry response must document %s", field)
				}
			}
			for _, field := range []string{"credential", "uuid", "password"} {
				if fields[field] != nil {
					t.Errorf("single entry response exposes %s", field)
				}
			}
		}
		if strings.HasPrefix(item.path, "/users/") {
			if len(path.Post.Parameters) != 0 {
				t.Fatalf("%s must not describe a path parameter", item.path)
			}
			var ids struct {
				MinItems    int
				MaxItems    int
				UniqueItems bool
			}
			if err := json.Unmarshal(schema.Properties["userIds"], &ids); err != nil || ids.MinItems != 2 || ids.MaxItems != 100 || !ids.UniqueItems {
				t.Fatalf("%s user selection limits missing: %+v %v", item.path, ids, err)
			}
			for _, field := range item.fields {
				if !slices.Contains(schema.Required, field) {
					t.Fatalf("%s schema does not require %s", item.path, field)
				}
			}
		}
		for _, field := range item.fields {
			if schema.Properties[field] == nil {
				t.Fatalf("%s schema missing %s", item.path, field)
			}
		}
		if item.path == "/users/batch-limit-override" && (schema.Properties["value"] == nil || slices.Contains(schema.Required, "value")) {
			t.Fatalf("%s schema must expose optional value for policy inheritance", item.path)
		}
	}
}
