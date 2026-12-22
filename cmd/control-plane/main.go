// Command control-plane runs RouteWeaver's local control-plane application.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"routeweaver/internal/backup"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/ipmeta"
	"routeweaver/internal/ipmetaupdate"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"routeweaver/internal/store"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	if e := run(); e != nil {
		log.Print(e)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) > 1 && os.Args[1] == "backup-schedule" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupSchedule(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-job" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupJob(ctx, os.Args[2:], os.Stdin, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-send-telegram" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupTelegram(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-restore" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupRestore(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-download" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupDownload(ctx, os.Args[2:], os.Stdin, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-upload" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupUpload(ctx, os.Args[2:], os.Stdin, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-export" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupExport(ctx, os.Args[2:], os.Stdin, os.Getenv)
	}
	if len(os.Args) > 1 && os.Args[1] == "backup-set" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runBackupSet(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Getenv)
	}
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		return fmt.Errorf("unknown control-plane command")
	}
	listen := flag.String("listen", "127.0.0.1:8080", "bind address; remote interfaces require TLS")
	subscriptionListen := flag.String("subscription-listen", "", "optional independent subscription bind address; remote interfaces require TLS")
	subscriptionOnlyDedicated := flag.Bool("subscription-only-dedicated", false, "serve subscriptions only on their dedicated listener")
	subscriptionPublicOrigin := flag.String("subscription-public-origin", "", "public HTTP or HTTPS origin for default subscription links")
	xrayGeoIP := flag.String("xray-geoip", "", "local Xray GeoIP data file for published server rules")
	xrayGeoSite := flag.String("xray-geosite", "", "local Xray GeoSite data file for published server rules")
	xrayGeoIPURL := flag.String("xray-geoip-url", "", "HTTPS source for Xray GeoIP data")
	xrayGeoSiteURL := flag.String("xray-geosite-url", "", "HTTPS source for Xray GeoSite data")
	xrayGeoIPDigest := flag.String("xray-geoip-sha256", "", "expected SHA-256 of the downloaded Xray GeoIP file")
	xrayGeoSiteDigest := flag.String("xray-geosite-sha256", "", "expected SHA-256 of the downloaded Xray GeoSite file")
	dbPath := flag.String("db", ".local/routeweaver.db", "encrypted SQLite database path")
	uiDir := flag.String("ui-dir", "web/dist", "built web UI directory")
	agentDistDir := flag.String("agent-dist-dir", "", "optional directory containing packaged node-agent, managed xray, and managed sing-box binaries for one-click VPS installation")
	demo := flag.Bool("demo", false, "isolated ephemeral demo with known local credentials; loopback only")
	tlsCert := flag.String("tls-cert", "", "TLS certificate path")
	tlsKey := flag.String("tls-key", "", "TLS private key path")
	subscriptionTLSCert := flag.String("subscription-tls-cert", "", "optional TLS certificate path for the subscription listener")
	subscriptionTLSKey := flag.String("subscription-tls-key", "", "optional TLS private key path for the subscription listener")
	trustedProxies := flag.String("trusted-proxy-cidrs", "", "comma-separated IP CIDRs of trusted X-Forwarded-For proxies; empty trusts no forwarded headers")
	recoverAccount := flag.String("recover-account", "", "offline recovery of an existing administrator username; temporary password from standard input")
	recoverReason := flag.String("recover-reason", "", "required audit reason for offline account recovery")
	recoverMFA := flag.Bool("recover-disable-mfa", false, "explicitly clear lost MFA during offline account recovery")
	oidcConfigPath := flag.String("oidc-config", "", "private JSON OIDC provider and explicit subject bindings; requires --public-origin")
	publicOriginFlag := flag.String("public-origin", "", "explicit external HTTPS origin behind a Host-preserving reverse proxy")
	backupArchiveMiB := flag.Int64("backup-max-archive-mib", 1024, "maximum encrypted backup upload/download MiB (1–1024)")
	backupRecordMiB := flag.Int("backup-max-record-mib", 32, "maximum logical backup record MiB (1–128)")
	backupRows := flag.Int("backup-max-rows", 2000000, "maximum logical backup rows (1–2000000)")
	backupScheduleDir := flag.String("backup-schedule-dir", "", "archive directory whose backup progress is shown in the panel")
	backupTimeout := flag.Duration("backup-timeout", 10*time.Minute, "bounded backup operation timeout (at most 10m)")
	autoIPDB := flag.Bool("ip-db-auto-update", true, "automatically download monthly DB-IP Lite databases (CC BY 4.0); no client IP lookups leave this server")
	ipDBCache := flag.String("ip-db-cache", "", "automatic IP database cache directory; defaults beside --db")
	countryDB := flag.String("ip-country-db", "", "optional local Country MMDB (GeoLite2/GeoIP2/DB-IP); disables automatic downloads")
	asnDB := flag.String("ip-asn-db", "", "optional local ASN MMDB (GeoLite2/GeoIP2/DB-IP); disables automatic downloads")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected control-plane command arguments")
	}
	if (*recoverMFA || *recoverReason != "") && *recoverAccount == "" {
		return fmt.Errorf("recovery options require --recover-account")
	}
	if *demo && *recoverAccount != "" {
		return fmt.Errorf("offline recovery cannot run in demo mode")
	}
	publicOrigin, originErr := httpapi.CanonicalPublicOrigin(*publicOriginFlag)
	if originErr != nil {
		return originErr
	}
	if *demo && publicOrigin != "" {
		return fmt.Errorf("demo mode cannot advertise a public origin")
	}
	if *backupArchiveMiB < 1 || *backupArchiveMiB > 1024 || *backupRecordMiB < 1 || *backupRecordMiB > 128 || *backupRows < 1 || *backupRows > 2000000 || *backupTimeout <= 0 {
		return fmt.Errorf("backup limits must be positive and within the documented hard bounds")
	}
	backupLimits, err := (backup.Limits{ArchiveBytes: *backupArchiveMiB << 20, RecordBytes: *backupRecordMiB << 20, Rows: *backupRows, Duration: *backupTimeout}).Normalize()
	if err != nil {
		return fmt.Errorf("backup limits: %w", err)
	}
	notificationBudget, err := notificationColdBudget(os.Getenv)
	if err != nil {
		return err
	}
	feedOrigin, err := httpapi.CanonicalSubscriptionOrigin(*subscriptionPublicOrigin)
	if err != nil {
		return err
	}
	if *subscriptionOnlyDedicated && (*subscriptionListen == "" || feedOrigin == "") {
		return fmt.Errorf("--subscription-only-dedicated requires --subscription-listen and --subscription-public-origin")
	}
	type listenerOptions struct {
		address, cert, key string
	}
	panelOptions := listenerOptions{*listen, *tlsCert, *tlsKey}
	subscriptionOptions := listenerOptions{*subscriptionListen, *subscriptionTLSCert, *subscriptionTLSKey}
	if subscriptionOptions.address == "" && (subscriptionOptions.cert != "" || subscriptionOptions.key != "") {
		return fmt.Errorf("subscription TLS options require --subscription-listen")
	}
	if subscriptionOptions.cert == "" && subscriptionOptions.key == "" {
		subscriptionOptions.cert, subscriptionOptions.key = panelOptions.cert, panelOptions.key
	}
	listenerConfigs := []listenerOptions{panelOptions}
	if subscriptionOptions.address != "" {
		listenerConfigs = append(listenerConfigs, subscriptionOptions)
	}
	for _, endpoint := range listenerConfigs {
		if (endpoint.cert == "") != (endpoint.key == "") {
			return fmt.Errorf("both TLS certificate and key are required for %q", endpoint.address)
		}
		host, _, err := net.SplitHostPort(endpoint.address)
		if err != nil {
			return fmt.Errorf("invalid listen address %q", endpoint.address)
		}
		ip := net.ParseIP(host)
		loopback := host == "localhost" || ip != nil && ip.IsLoopback()
		if *demo && !loopback {
			return fmt.Errorf("demo mode is restricted to loopback")
		}
		if !loopback && endpoint.cert == "" {
			return fmt.Errorf("remote binding %q requires a TLS certificate and key", endpoint.address)
		}
	}
	type listenerCertificates [2]*tls.Certificate
	var certificates atomic.Pointer[listenerCertificates]
	loadCertificates := func() error {
		var next listenerCertificates
		for i, endpoint := range listenerConfigs {
			if endpoint.cert == "" {
				continue
			}
			if i == 1 && *subscriptionTLSCert == "" {
				next[i] = next[0]
				continue
			}
			pair, err := tls.LoadX509KeyPair(endpoint.cert, endpoint.key)
			if err != nil {
				return fmt.Errorf("load TLS credentials for %q: %w", endpoint.address, err)
			}
			next[i] = &pair
		}
		certificates.Store(&next)
		return nil
	}
	if err := loadCertificates(); err != nil {
		return err
	}
	tlsConfigFor := func(index int) *tls.Config {
		if certificates.Load()[index] == nil {
			return nil
		}
		return &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return certificates.Load()[index], nil
		}}
	}
	panelTLS, subscriptionTLS := tlsConfigFor(0), tlsConfigFor(1)
	var key []byte
	adminToken := os.Getenv("ROUTEWEAVER_ADMIN_TOKEN")
	username, password := os.Getenv("ROUTEWEAVER_ADMIN_USERNAME"), os.Getenv("ROUTEWEAVER_ADMIN_PASSWORD")
	cleanup := func() {}
	if *demo {
		dir, e := os.MkdirTemp("", "routeweaver-demo-")
		if e != nil {
			return e
		}
		cleanup = func() { os.RemoveAll(dir) }
		*dbPath = filepath.Join(dir, "state.db")
		key = make([]byte, 32)
		if _, e = rand.Read(key); e != nil {
			cleanup()
			return e
		}
		adminToken = ""
		username = "routeweaver"
		password = "local-demo-password"
	} else {
		key, err = hex.DecodeString(os.Getenv("ROUTEWEAVER_MASTER_KEY"))
		if err != nil || len(key) != 32 {
			return fmt.Errorf("ROUTEWEAVER_MASTER_KEY must be 64 hexadecimal characters (32 bytes), supplied by the operator")
		}
		if adminToken != "" && len(adminToken) < 32 {
			return fmt.Errorf("ROUTEWEAVER_ADMIN_TOKEN must be at least 32 characters")
		}
		if (username == "") != (password == "") {
			return fmt.Errorf("supply both ROUTEWEAVER_ADMIN_USERNAME and ROUTEWEAVER_ADMIN_PASSWORD for initial setup")
		}
	}
	defer cleanup()
	canonicalPath, pathErr := store.CanonicalDatabasePath(*dbPath)
	if pathErr != nil {
		return pathErr
	}
	*dbPath = canonicalPath
	if *recoverAccount != "" {
		info, err := os.Stat(*dbPath)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("offline recovery requires an existing regular database file")
		}
	}
	releaseLock, e := store.AcquireDatabaseProcessLock(*dbPath)
	if e != nil {
		return e
	}
	defer releaseLock()
	s, e := store.Open(*dbPath, key)
	if e != nil {
		return fmt.Errorf("open state: %w", e)
	}
	defer s.Close()
	if *recoverAccount != "" {
		password, e := readRecoveryPassword(os.Stdin)
		if e != nil {
			return e
		}
		if e = s.RecoverAdministrator(*recoverAccount, password, *recoverReason, *recoverMFA, time.Now()); e != nil {
			return fmt.Errorf("offline recovery failed: %w", e)
		}
		log.Print("Offline administrator recovery committed; previous sessions revoked and password change required")
		return nil
	}
	if username != "" {
		if e = s.EnsureAdmin(username, password); e != nil {
			return fmt.Errorf("initialize administrator: %w", e)
		}
	}
	restoreDir, e := filepath.Abs(filepath.Join(filepath.Dir(*dbPath), "restore-staging"))
	if e != nil {
		return fmt.Errorf("resolve restore directory: %w", e)
	}
	proxyCIDRs := []string{}
	if strings.TrimSpace(*trustedProxies) != "" {
		proxyCIDRs = strings.Split(*trustedProxies, ",")
	}
	if *demo && *oidcConfigPath != "" {
		return fmt.Errorf("OIDC is unavailable in demo mode")
	}
	oidcProvider, err := configuredOIDC(*oidcConfigPath, publicOrigin)
	if err != nil {
		return err
	}
	ipMetadata, err := ipmeta.Open(*countryDB, *asnDB)
	if err != nil {
		return fmt.Errorf("IP metadata: %w", err)
	}
	var ipUpdater *ipmetaupdate.Updater
	if *autoIPDB && !*demo && *countryDB == "" && *asnDB == "" {
		cache := *ipDBCache
		if cache == "" {
			cache = filepath.Join(filepath.Dir(*dbPath), "ip-databases")
		}
		ipUpdater, err = ipmetaupdate.NewUpdater(cache)
		if err != nil {
			log.Printf("IP database cache unavailable; IP metadata disabled: %v", err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	geoCtx, cancelGeo := context.WithTimeout(ctx, 10*time.Second)
	geoData, err := loadXrayGeoData(geoCtx, resources.New(resources.Options{
		MaxBytes: controlprotocol.MaxGeoDataFileBytes,
	}).Fetch, []xrayGeoDataSource{
		{name: "geoip.dat", path: *xrayGeoIP, url: *xrayGeoIPURL, sha256: *xrayGeoIPDigest},
		{name: "geosite.dat", path: *xrayGeoSite, url: *xrayGeoSiteURL, sha256: *xrayGeoSiteDigest},
	})
	cancelGeo()
	if err != nil {
		log.Printf("Xray geodata unavailable at startup; continuing without geodata: %v", err)
		geoData = nil
	}
	if len(geoData) != 0 {
		if _, err := controlprotocol.ArtifactDigest(geoData); err != nil {
			log.Printf("invalid Xray geodata package at startup; continuing without geodata: %v", err)
			geoData = nil
		}
	}
	resolvedAgentDistDir := strings.TrimSpace(*agentDistDir)
	if resolvedAgentDistDir != "" {
		if err := httpapi.ValidateAgentDistDir(resolvedAgentDistDir); err != nil {
			return err
		}
	} else {
		resolvedAgentDistDir = discoverAgentDistDir()
	}
	apiOptions := httpapi.Options{XrayGeoData: geoData, SubscriptionOnlyDedicated: *subscriptionOnlyDedicated, SubscriptionPublicOrigin: feedOrigin, IPMetadata: ipMetadata, OIDC: oidcProvider, TrustedProxyCIDRs: proxyCIDRs, PublicOrigin: publicOrigin, AdminToken: adminToken, UIDir: *uiDir, AgentDistDir: resolvedAgentDistDir, SecureCookies: panelOptions.cert != "", BackupRestoreDir: restoreDir, BackupRestoreKey: key, BackupLimits: backupLimits, BackupScheduleDir: *backupScheduleDir, AsyncRollout: true}
	if ipUpdater != nil {
		apiOptions.IPMetadata = ipUpdater
		apiOptions.RequestIPMetadataRefresh = ipUpdater.RequestRefresh
		apiOptions.IPMetadataRefreshStatus = ipUpdater.Status
	}
	registry := render.Default()
	bind := func(options listenerOptions, tlsConfig *tls.Config) (serverBinding, error) {
		listener, err := listenControlPlane(context.Background(), options.address)
		if err != nil {
			return serverBinding{}, err
		}
		server := &http.Server{Addr: options.address, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
		return serverBinding{server: server, listener: listener}, nil
	}
	scheme := func(endpoint serverBinding) string {
		if endpoint.server.TLSConfig != nil {
			return "https"
		}
		return "http"
	}
	reloadTLS := make(chan os.Signal, 1)
	signal.Notify(reloadTLS, syscall.SIGHUP)
	defer signal.Stop(reloadTLS)
	panel, err := bind(panelOptions, panelTLS)
	if err != nil {
		return err
	}
	defer panel.listener.Close()
	bindings := []serverBinding{panel}
	if subscriptionOptions.address != "" {
		subscriptions, err := bind(subscriptionOptions, subscriptionTLS)
		if err != nil {
			return fmt.Errorf("subscription listener: %w", err)
		}
		defer subscriptions.listener.Close()
		apiOptions.SubscriptionListener = &httpapi.SubscriptionListenerStatus{
			Address: subscriptions.listener.Addr().String(),
			Scheme:  scheme(subscriptions),
		}
		panel.server.Handler, subscriptions.server.Handler = httpapi.NewWithSubscriptionListener(s, registry, apiOptions)
		bindings = append(bindings, subscriptions)
		log.Printf("RouteWeaver subscriptions listening at %s://%s", scheme(subscriptions), subscriptions.listener.Addr())
	} else {
		panel.server.Handler = httpapi.NewWithOptions(s, registry, apiOptions)
	}
	log.Printf("RouteWeaver listening at %s://%s", scheme(panel), panel.listener.Addr())
	if *demo {
		log.Print("Ephemeral local demo: username routeweaver; password local-demo-password. State is removed on exit.")
	}
	if ipUpdater != nil {
		ipUpdaterCtx, cancelIPUpdater := context.WithCancel(ctx)
		ipUpdaterDone := make(chan struct{})
		go func() {
			defer close(ipUpdaterDone)
			ipUpdater.Run(ipUpdaterCtx, func(err error) { log.Printf("IP database update warning: %v", err) })
		}()
		defer func() { cancelIPUpdater(); <-ipUpdaterDone }()
	}
	subscriptionCtx, cancelSubscriptions := context.WithCancel(ctx)
	subscriptionsDone := make(chan struct{})
	go func() {
		defer close(subscriptionsDone)
		httpapi.RunSourceSubscriptions(subscriptionCtx, s)
	}()
	defer func() { cancelSubscriptions(); <-subscriptionsDone }()
	networkCtx, cancelNetwork := context.WithCancel(ctx)
	networkDone := make(chan struct{})
	go func() { defer close(networkDone); httpapi.RunNetworkMonitors(networkCtx, s) }()
	defer func() { cancelNetwork(); <-networkDone }()
	coreCleanupCtx, cancelCoreCleanup := context.WithCancel(ctx)
	coreCleanupDone := make(chan struct{})
	go func() {
		defer close(coreCleanupDone)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		opPruneTick := 0
		for {
			cleanupCtx, cleanupCancel := context.WithTimeout(coreCleanupCtx, 5*time.Second)
			if err := s.PruneNodeResourceHistories(cleanupCtx, time.Now().UTC()); err != nil && coreCleanupCtx.Err() == nil {
				log.Print("Resource history retention cleanup failed")
			}
			cleanupCancel()
			if err := s.PruneRawCoreLogs(time.Now().UTC()); err != nil {
				log.Print("Raw core log retention cleanup failed")
			}
			if err := s.PruneCoreDiagnostics(time.Now().UTC()); err != nil {
				log.Print("Core diagnostic retention cleanup failed")
			}
			if opPruneTick%10 == 0 {
				opCtx, opCancel := context.WithTimeout(coreCleanupCtx, 60*time.Second)
				stats, err := s.PruneOperationalHistory(opCtx, time.Now().UTC(), 2*time.Hour, 500)
				opCancel()
				if err != nil && coreCleanupCtx.Err() == nil {
					log.Printf("Operational history retention cleanup warning: %v (pruned so far: leases=%d budgets=%d inbox=%d)", err, stats.LeasesDeleted, stats.BudgetsDeleted, stats.InboxDeleted)
					opPruneTick = -1 // continue draining on next minute tick
				} else if stats.Total() > 0 {
					log.Printf("Operational history pruned: leases=%d budgets=%d inbox=%d", stats.LeasesDeleted, stats.BudgetsDeleted, stats.InboxDeleted)
				}
			}
			opPruneTick++
			select {
			case <-coreCleanupCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() { cancelCoreCleanup(); <-coreCleanupDone }()
	notificationCtx, cancelNotifications := context.WithCancel(ctx)
	notificationsDone := make(chan struct{})
	go func() {
		defer close(notificationsDone)
		httpapi.RunNotificationsWithBudget(notificationCtx, s, time.Minute, notificationBudget, *backupScheduleDir, func(err error) {
			// RunNotifications supplies only sanitized operational classes.
			log.Printf("Background notifications: %v", err)
		})
	}()
	defer func() { cancelNotifications(); <-notificationsDone }()
	return serveBindings(ctx, bindings, reloadTLS, func() {
		if panelTLS == nil && subscriptionTLS == nil {
			return
		}
		if err := loadCertificates(); err != nil {
			log.Printf("TLS reload failed; keeping current certificates: %v", err)
		} else {
			log.Print("TLS certificates reloaded")
		}
	}, 10*time.Second)
}

type serverBinding struct {
	server   *http.Server
	listener net.Listener
}

func serveBindings(ctx context.Context, bindings []serverBinding, reloadTLS <-chan os.Signal, onReloadTLS func(), shutdownTimeout time.Duration) error {
	done := make(chan error, len(bindings))
	for _, endpoint := range bindings {
		endpoint := endpoint
		defer endpoint.server.Close()
		go func() {
			if endpoint.server.TLSConfig != nil {
				done <- endpoint.server.ServeTLS(endpoint.listener, "", "")
			} else {
				done <- endpoint.server.Serve(endpoint.listener)
			}
		}()
	}
	shutdownAll := func(firstErr error, remaining int) error {
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		var errs []error
		if firstErr != nil && !errors.Is(firstErr, http.ErrServerClosed) {
			errs = append(errs, firstErr)
		}
		for _, endpoint := range bindings {
			if err := endpoint.server.Shutdown(shutdown); err != nil {
				errs = append(errs, err)
				_ = endpoint.server.Close()
			}
		}
		for i := 0; i < remaining; i++ {
			if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
	for {
		select {
		case err := <-done:
			return shutdownAll(err, len(bindings)-1)
		case <-reloadTLS:
			if onReloadTLS != nil {
				onReloadTLS()
			}
		case <-ctx.Done():
			return shutdownAll(nil, len(bindings))
		}
	}
}

func discoverAgentDistDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exeDir := filepath.Dir(exe)
	for _, candidate := range []string{filepath.Join(exeDir, "agent-dist"), exeDir} {
		if httpapi.ValidateAgentDistDir(candidate) == nil {
			return candidate
		}
	}
	return ""
}
