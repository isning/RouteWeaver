#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"
MODE=${1:-parsers}
case "$MODE" in parsers|runtime) ;; *) echo 'Usage: scripts/native-cores.sh [parsers|runtime]' >&2; exit 2 ;; esac
export ROUTEWEAVER_NATIVE_STAGE="$MODE"
if [[ "$MODE" == runtime && -z "${ROUTEWEAVER_NATIVE_PROCESS_TESTS:-}" ]]; then
  echo 'Choose explicit local process targets using ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray or xray,sing-box. No process tests ran.' >&2
  exit 2
fi
if [[ -z "${ROUTEWEAVER_CORE_BIN_DIR:-}" ]]; then
  if [[ -d "$ROOT/bin/cores" ]]; then
    export ROUTEWEAVER_CORE_BIN_DIR="$ROOT/bin/cores"
  else
    export ROUTEWEAVER_CORE_BIN_DIR=/workspace/shared/routeweaver-tools/cores
  fi
fi
export ROUTEWEAVER_MIHOMO_BIN=${ROUTEWEAVER_MIHOMO_BIN:-"$ROUTEWEAVER_CORE_BIN_DIR/mihomo"}
export ROUTEWEAVER_SINGBOX_BIN=${ROUTEWEAVER_SINGBOX_BIN:-"$ROUTEWEAVER_CORE_BIN_DIR/sing-box"}
export ROUTEWEAVER_SINGBOX_1_14_4_BIN=${ROUTEWEAVER_SINGBOX_1_14_4_BIN:-"$ROUTEWEAVER_CORE_BIN_DIR/sing-box-1.14.4"}
export ROUTEWEAVER_XRAY_BIN=${ROUTEWEAVER_XRAY_BIN:-"$ROUTEWEAVER_CORE_BIN_DIR/xray"}
export ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN=${ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN:-"$ROUTEWEAVER_CORE_BIN_DIR/xray-26.10.31"}
export ROUTEWEAVER_MANAGED_XRAY_BIN=${ROUTEWEAVER_MANAGED_XRAY_BIN:-"$ROOT/bin/routeweaver-xray"}
export ROUTEWEAVER_MANAGED_SINGBOX_BIN=${ROUTEWEAVER_MANAGED_SINGBOX_BIN:-"$ROOT/bin/routeweaver-sing-box"}
unset ROUTEWEAVER_UPDATE_FIXTURES
python3 - <<'PY'
import hashlib,json,os
from pathlib import Path
env={
    'mihomo':'ROUTEWEAVER_MIHOMO_BIN',
    'sing-box':'ROUTEWEAVER_SINGBOX_BIN',
    'sing-box-1.14.4':'ROUTEWEAVER_SINGBOX_1_14_4_BIN',
    'xray':'ROUTEWEAVER_XRAY_BIN',
    'xray-26.10.31':'ROUTEWEAVER_CLIENT_XRAY_CURRENT_BIN',
}
for core in json.loads(Path('scripts/core-lock.json').read_text())['cores']:
    if core['id'] not in env:
        raise SystemExit(f"Unknown compatibility core pin in core-lock.json: {core['id']}")
    path=Path(os.environ[env[core['id']]])
    if path.is_symlink() or not path.is_file() or not os.access(path,os.X_OK):
        raise SystemExit(f"Required native executable is missing or unsafe: {path}. Run python3 scripts/bootstrap-cores.py; no native tests were passed.")
    if hashlib.sha256(path.read_bytes()).hexdigest()!=core['executableSHA256']:
        raise SystemExit(f"Native executable differs from pinned release: {path}; refusing to label it validated.")
    # The agent tests use a directory; do not silently validate a different copy.
    agent_path=Path(os.environ['ROUTEWEAVER_CORE_BIN_DIR'])/core['id']
    if agent_path.is_symlink() or not agent_path.is_file() or hashlib.sha256(agent_path.read_bytes()).hexdigest()!=core['executableSHA256']:
        raise SystemExit(f"Agent native executable missing or differs from pin: {agent_path}")
    if 'archiveSHA256' in core:
        archive=Path(os.environ['ROUTEWEAVER_CORE_BIN_DIR'])/(core['id']+'.download')
        if archive.is_symlink() or not archive.is_file() or hashlib.sha256(archive.read_bytes()).hexdigest()!=core['archiveSHA256']:
            raise SystemExit(f"Required native archive is missing, unsafe or differs from pin: {archive}")
    print(f"Pinned native executable: {core['id']} {core['version']}")
PY
SB_TAGS="with_gvisor,with_quic,with_dhcp,with_wireguard,with_utls,with_acme,with_clash_api,with_tailscale,with_ccm,with_ocm,with_cloudflared,with_naive_outbound,with_usbip,with_openvpn,with_openconnect,badlinkname,tfogo_checklinkname0,with_purego"
scripts/go.sh -C runtimes/xray build -trimpath -buildvcs=false -o "$ROUTEWEAVER_MANAGED_XRAY_BIN" ./cmd/routeweaver-xray
CGO_ENABLED=0 scripts/go.sh -C runtimes/sing-box build -trimpath -buildvcs=false -tags "$SB_TAGS" -o "$ROUTEWEAVER_MANAGED_SINGBOX_BIN" ./cmd/routeweaver-sing-box
mkdir -p bin/verification
REPORT="bin/verification/native-$MODE.jsonl"
if [[ "$MODE" == parsers ]]; then
  scripts/go.sh test -json -p=1 -count=1 -timeout=120s -run 'TestNative(Client|Server|VLESS|Trojan|VMess|Hysteria2Configuration|TUICConfiguration|CompletedProtocolOptions|AnyTLSConfiguration|AnyTLSViaSOCKSConfiguration|AnyTLSViaTrojanConfiguration|AnyTLSViaTwoTrojanConfiguration|AnyTLSViaVLESSConfiguration|RemoteRuleResourceDownloadRoute|Pinned|Check|Version|Template|MultiPrincipal|Override|Owned)|^TestNativeMixedConnectorChain$|TestImportedProcessedVLESSPassesBothNativeClients' ./internal/render ./internal/agent ./internal/httpapi ./internal/integration | tee "$REPORT"
else
  xray_client_test=''
  if [[ ",${ROUTEWEAVER_NATIVE_PROCESS_TESTS}," == *,xray,* ]]; then
    xray_client_test='|^TestNativeXrayFullClientRoutesPortComplement$|^TestNativeXrayFullClientRoutesDomainRegexTraffic$'
  fi
  singbox_process_tests=''
  mihomo_sticky_test=''
  if [[ ",${ROUTEWEAVER_CLIENT_PROCESS_TESTS:-}," == *,mihomo,* ]]; then
    mihomo_sticky_test='|^TestNativeMihomoStickySessionsKeepTargetOnOneProxy$'
  fi
  if [[ ",${ROUTEWEAVER_NATIVE_PROCESS_TESTS}," == *,sing-box,* ]]; then
    singbox_process_tests='|^TestNativeSingBoxFleetMultiListenerLifecycle$'
  fi
  scripts/go.sh test -json -p=1 -count=1 -timeout=300s -run '^TestNative(SupervisorLifecycleAndRestart|XrayTwoHopLoopbackRoundtrip|MixedConnectorChainLoopback|ServerRoutesByAuthenticatedPrincipal)$|^TestNativePublishedManaged(XrayBatchRevocation|SingBoxBatchRevocation|XrayHTTPUsesSubscriptionCredentials|SingBoxHTTPUsesSubscriptionCredentials|XraySOCKSUsesSubscriptionCredentials|SingBoxSOCKSUsesSubscriptionCredentials)$|^TestNativePublishedSingBoxMixedUsesSubscriptionCredentials$|^TestNativeCopiedMultiListenerDeployment$|^TestNativeSingBoxSOCKS4ShareLinkRoundTrip$|^TestRenderedTwoHopRouteHasNoDirectFallback$|^TestNativeSharedVLESSIngressKeepsPrincipalPathsSeparate$|^TestNativeFleetConfigureStopStartAndRollback$|^TestNativeAnyTLSViaVLESSLoopback$|^TestNativeAnyTLSViaTwoTrojanLoopback$|^TestNativeAnyTLSViaTrojanLoopback$|^TestNativeAnyTLSViaSOCKSLoopback$|^TestNativeAnyTLSLoopback$|^TestNativeHysteria2Loopback$|^TestNativeTUICStreamRelayLoopback$|^TestNativeEndpointProtocolsLoopback$|^TestNativeInvitedUserDownloadedClientTraffic$|^TestNativeDownloadedClientConfiguredDNS$|^TestNativePublishedClientDNSDomainRule$'"$xray_client_test$singbox_process_tests$mihomo_sticky_test" ./internal/agent ./internal/integration ./internal/httpapi ./internal/render | tee "$REPORT"
fi
python3 - "$REPORT" <<'PY'
import json,os,sys
events=[json.loads(line) for line in open(sys.argv[1]) if line.strip()]
mode=os.environ['ROUTEWEAVER_NATIVE_STAGE']
required={('routeweaver/internal/render','TestNativeTrojanConfigurationMatrix'),('routeweaver/internal/render','TestNativeVMessConfigurationMatrix'),('routeweaver/internal/render','TestNativeClientNodesOnlyConsumption'),('routeweaver/internal/httpapi','TestNativeOwnedRuleFileBundles'),('routeweaver/internal/render','TestNativeClientFixtures'),('routeweaver/internal/render','TestNativeRemoteRuleResourceDownloadRoute'),('routeweaver/internal/render','TestNativeMultiPrincipalVLESSFixtures'),('routeweaver/internal/render','TestNativeVLESSClientFixtures'),('routeweaver/internal/render','TestNativeServerFixtures'),('routeweaver/internal/agent','TestNativePinnedBinariesWhenExplicitlyAvailable'),('routeweaver/internal/httpapi','TestNativeTemplateFollowedProfileUpdate'),('routeweaver/internal/httpapi','TestNativeOverridePublishedArtifactsPassPinnedNativeParsers'),('routeweaver/internal/integration','TestImportedProcessedVLESSPassesBothNativeClients')}
required.add(('routeweaver/internal/render','TestNativeMultiPrincipalPasswordFixtures'))
required.add(('routeweaver/internal/render','TestNativeHysteria2Configuration'))
required.add(('routeweaver/internal/render','TestNativeTUICConfiguration'))
required.add(('routeweaver/internal/render','TestNativeCompletedProtocolOptions'))
required.add(('routeweaver/internal/render','TestNativeServerListenerNetworkOptions'))
required.add(('routeweaver/internal/render','TestNativeAnyTLSConfiguration'))
required.add(('routeweaver/internal/render','TestNativeAnyTLSViaSOCKSConfiguration'))
required.add(('routeweaver/internal/render','TestNativeAnyTLSViaTrojanConfiguration'))
required.add(('routeweaver/internal/render','TestNativeAnyTLSViaTwoTrojanConfiguration'))
required.add(('routeweaver/internal/render','TestNativeAnyTLSViaVLESSConfiguration'))
allowed_skips=set()
required.update({('routeweaver/internal/render','TestNativeMixedConnectorChain'),('routeweaver/internal/render','TestNativeVLESSTransportMatrix')})
if mode=='parsers':
    # These parser-stage cases intentionally require activation or a server
    # authentication mode this product does not expose. Runtime acceptance is
    # a separate explicitly selected gate; SS2022 ChaCha remains unsupported
    # for per-user listener credentials.
    allowed_skips.update({
        'TestNativeServerRoutesByAuthenticatedPrincipal/xray',
        'TestNativeServerRoutesByAuthenticatedPrincipal/sing-box',
        'TestNativeCompletedProtocolOptions/managed-xray/2022-blake3-chacha20-poly1305',
        'TestNativeCompletedProtocolOptions/managed-sing-box/2022-blake3-chacha20-poly1305',
    })
    reality_clock = 'TestNativeServerRealityClockTolerance'
    required.update(('routeweaver/internal/render', reality_clock + suffix)
                    for suffix in ('', '/26.10.31-rw1', '/1.14.4-rw1'))
if mode=='runtime':
    clients=set(filter(None,os.environ.get('ROUTEWEAVER_CLIENT_PROCESS_TESTS','').split(',')))
    standard_clients = {'mihomo', 'sing-box'}
    traffic_clients = standard_clients | {'auto-mihomo', 'auto-sing-box', 'sing-box-current', 'xray', 'historical-xray', 'xray-to-sing-box'}
    if clients - traffic_clients:raise SystemExit('Unknown native client process selection')
    selected=set(os.environ['ROUTEWEAVER_NATIVE_PROCESS_TESTS'].split(','))
    if not selected or selected-{'xray','sing-box'}:raise SystemExit('Unknown or empty native process selection')
    mixed='TestNativeMixedConnectorChainLoopback'
    base='TestNativeSupervisorLifecycleAndRestart'
    required={('routeweaver/internal/agent',base+'/'+core) for core in selected}
    allowed_skips={base+'/'+core for core in {'xray','sing-box'}-selected}
    required.update({('routeweaver/internal/integration',mixed+'/'+core) for core in selected})
    allowed_skips.update({mixed+'/'+core for core in {'xray','sing-box'}-selected})
    if 'xray' in selected:
        port_complement = 'TestNativeXrayFullClientRoutesPortComplement'
        required.update(('routeweaver/internal/render', port_complement + suffix)
                        for suffix in ('', '/26.3.27'))
        domain_regex = 'TestNativeXrayFullClientRoutesDomainRegexTraffic'
        required.update(('routeweaver/internal/render', domain_regex + suffix)
                        for suffix in ('', '/26.10.31'))
    if 'mihomo' in clients:
        required.add(('routeweaver/internal/integration','TestNativeMihomoStickySessionsKeepTargetOnOneProxy'))
    else:
        allowed_skips.add('TestNativeMihomoStickySessionsKeepTargetOnOneProxy')
    if 'sing-box' in selected:
        required.add(('routeweaver/internal/httpapi', 'TestNativeSingBoxFleetMultiListenerLifecycle'))
    copy_test = 'TestNativeCopiedMultiListenerDeployment'
    required.add(('routeweaver/internal/httpapi', copy_test))
    required.update(('routeweaver/internal/httpapi', copy_test+'/'+core+suffix)
                    for core in selected for suffix in ('', '/direct', '/system_services'))
    socks4_test = 'TestNativeSingBoxSOCKS4ShareLinkRoundTrip'
    if 'sing-box' in selected:
        required.add(('routeweaver/internal/render', socks4_test))
        required.update(('routeweaver/internal/render', f'{socks4_test}/{version}/{protocol}')
                        for version in ('1.14.3',) for protocol in ('socks4', 'socks4a'))
    else:
        allowed_skips.add(socks4_test)
    batch_revocation = 'TestNativePublishedManagedXrayBatchRevocation'
    if 'xray' in selected:
        required.add(('routeweaver/internal/httpapi', batch_revocation))
        required.add(('routeweaver/internal/httpapi', 'TestNativePublishedManagedXrayHTTPUsesSubscriptionCredentials'))
        required.add(('routeweaver/internal/httpapi', 'TestNativePublishedManagedXraySOCKSUsesSubscriptionCredentials'))
    else:
        allowed_skips.update({
            batch_revocation,
            'TestNativePublishedManagedXrayHTTPUsesSubscriptionCredentials',
            'TestNativePublishedManagedXraySOCKSUsesSubscriptionCredentials',
        })
    sing_box_batch_revocation = 'TestNativePublishedManagedSingBoxBatchRevocation'
    mixed_subscription = 'TestNativePublishedSingBoxMixedUsesSubscriptionCredentials'
    managed_proxy_subscriptions = {
        f'TestNativePublishedManagedSingBox{protocol}UsesSubscriptionCredentials'
        for protocol in ('HTTP', 'SOCKS')
    }
    if {'sing-box', 'xray'} <= selected:
        required.add(('routeweaver/internal/httpapi', sing_box_batch_revocation))
        required.update(('routeweaver/internal/httpapi', name) for name in managed_proxy_subscriptions)
        required.add(('routeweaver/internal/httpapi', mixed_subscription))
    else:
        allowed_skips.update({sing_box_batch_revocation, mixed_subscription} | managed_proxy_subscriptions)
    if {'sing-box', 'xray'} <= selected:
        required.update(('routeweaver/internal/integration', name) for name in (
            'TestNativeAnyTLSViaTrojanLoopback',
            'TestNativeAnyTLSViaTwoTrojanLoopback',
            'TestNativeAnyTLSViaVLESSLoopback',
        ))
    else:
        allowed_skips.update({
            'TestNativeAnyTLSViaTrojanLoopback',
            'TestNativeAnyTLSViaTwoTrojanLoopback',
            'TestNativeAnyTLSViaVLESSLoopback',
        })
    if 'sing-box' in selected:
        required.add(('routeweaver/internal/integration','TestNativeHysteria2Loopback'))
        required.update(('routeweaver/internal/integration', 'TestNativeTUICStreamRelayLoopback' + suffix)
                        for suffix in ('', '/roundtrip-and-stop'))
        required.add(('routeweaver/internal/integration','TestNativeAnyTLSLoopback'))
        required.add(('routeweaver/internal/integration','TestNativeAnyTLSViaSOCKSLoopback'))
    else:
        allowed_skips.add('TestNativeHysteria2Loopback')
        allowed_skips.add('TestNativeTUICStreamRelayLoopback')
        allowed_skips.add('TestNativeAnyTLSLoopback')
        allowed_skips.add('TestNativeAnyTLSViaSOCKSLoopback')
    principal_route_test = 'TestNativeServerRoutesByAuthenticatedPrincipal'
    required.update(('routeweaver/internal/integration', principal_route_test + '/' + core)
                    for core in selected)
    allowed_skips.update(principal_route_test + '/' + core
                         for core in {'xray', 'sing-box'} - selected)
    xray_fleet = 'TestNativeFleetConfigureStopStartAndRollback'
    xray_fleet_cases = {xray_fleet + suffix for suffix in ('', '/single_listeners', '/multiple_listeners_on_one_instance')}
    if 'xray' in selected:
        required.add(('routeweaver/internal/integration','TestNativeEndpointProtocolsLoopback'))
        required.add(('routeweaver/internal/agent','TestNativeXrayTwoHopLoopbackRoundtrip'))
        required.add(('routeweaver/internal/integration','TestRenderedTwoHopRouteHasNoDirectFallback'))
        required.add(('routeweaver/internal/integration','TestNativeSharedVLESSIngressKeepsPrincipalPathsSeparate'))
        required.update(('routeweaver/internal/httpapi', name) for name in xray_fleet_cases)
    else:
        allowed_skips.add('TestNativeEndpointProtocolsLoopback')
        allowed_skips.add('TestNativeXrayTwoHopLoopbackRoundtrip')
        allowed_skips.add('TestRenderedTwoHopRouteHasNoDirectFallback')
        allowed_skips.add('TestNativeSharedVLESSIngressKeepsPrincipalPathsSeparate')
        allowed_skips.update(xray_fleet_cases)
    for client_base, supported in (
        ('TestNativeInvitedUserDownloadedClientTraffic', traffic_clients),
        ('TestNativeDownloadedClientConfiguredDNS', standard_clients),
    ):
        required.update({('routeweaver/internal/httpapi',client_base+'/'+client) for client in clients & supported})
        allowed_skips.update({client_base+'/'+client for client in supported - clients})
    domain_dns_clients = standard_clients | {'xray'}
    domain_dns_test = 'TestNativePublishedClientDNSDomainRule'
    domain_dns_cases = {
        'mihomo': ('mihomo-static-answer', 'mihomo-exact', 'mihomo-suffix'),
        'sing-box': ('sing-box-static-answer', 'sing-box-exact', 'sing-box-suffix',
                     'sing-box-keyword', 'sing-box-regex', 'sing-box-current-regex'),
        'xray': ('xray-static-answer', 'xray-exact', 'xray-suffix', 'xray-keyword',
                 'xray-regex', 'xray-historical-regex'),
    }
    for client in domain_dns_clients:
        cases = {('routeweaver/internal/httpapi', domain_dns_test+'/'+case)
                 for case in domain_dns_cases[client]}
        if client in clients:
            required.update(cases)
        else:
            allowed_skips.update(test for _, test in cases)
    encrypted_dns_base = 'TestNativeDownloadedClientConfiguredDNS/'
    encrypted_dns_clients = standard_clients | {'xray', 'historical-xray'}
    for transport in ('https', 'quic'):
        required.update({('routeweaver/internal/httpapi', encrypted_dns_base+client+'-'+transport) for client in clients & encrypted_dns_clients})
        allowed_skips.update({encrypted_dns_base+client+'-'+transport for client in encrypted_dns_clients - clients})
passed={(e.get('Package'),e.get('Test')) for e in events if e.get('Action')=='pass'}
skipped=[e.get('Package','')+':'+e.get('Test','') for e in events if e.get('Action')=='skip' and e.get('Test') not in allowed_skips]
missing=required-passed
if missing or skipped:raise SystemExit(f'Requested native gate incomplete: missing/failed={sorted(missing)}, skipped={skipped}')
if mode=='runtime':print('PASS: selected isolated process lifecycle tests: '+','.join(sorted(selected))+'. Not requested: '+','.join(sorted({'xray','sing-box'}-selected))+'.')
else:print('PASS: required pinned native parser fixtures. Process activation was not tested by this stage.')
if mode=='runtime':print('Client process selection passed: '+(','.join(sorted(clients)) or 'none requested')+'. Not requested: '+','.join(sorted({'mihomo','sing-box'}-clients))+'.')
print('This is not proof of production network reachability, traffic throughput or live quota enforcement.')
PY
