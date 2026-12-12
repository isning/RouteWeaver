"""Offline event-checker tests; no native process is launched or claimed."""
import json
import os
import re
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
CLIENT = "TestNativeInvitedUserDownloadedClientTraffic"
DNS_CLIENT = "TestNativeDownloadedClientConfiguredDNS"
DOMAIN_DNS_CLIENT = "TestNativePublishedClientDNSDomainRule"
XRAY_FLEET = "TestNativeFleetConfigureStopStartAndRollback"
SINGBOX_FLEET = "TestNativeSingBoxFleetMultiListenerLifecycle"
PORT_COMPLEMENT = "TestNativeXrayFullClientRoutesPortComplement"
DOMAIN_REGEX = "TestNativeXrayFullClientRoutesDomainRegexTraffic"
MIXED = "TestNativeMixedConnectorChainLoopback"
SERVER = [
    "TestNativeSupervisorLifecycleAndRestart/xray",
    "TestNativeSupervisorLifecycleAndRestart/sing-box",
    "TestNativeXrayTwoHopLoopbackRoundtrip",
]
INTEGRATION = [
    "TestNativeEndpointProtocolsLoopback",
    "TestRenderedTwoHopRouteHasNoDirectFallback",
    "TestNativeSharedVLESSIngressKeepsPrincipalPathsSeparate",
    "TestNativeServerRoutesByAuthenticatedPrincipal",
    "TestNativeServerRoutesByAuthenticatedPrincipal/xray",
    "TestNativeServerRoutesByAuthenticatedPrincipal/sing-box",
]


class ClientNativeGateTests(unittest.TestCase):
    def check(self, client_action="pass", omit=False, selected="mihomo,sing-box", dns_action="pass", omit_dns=False, omit_dns_domain=False, mixed_action="pass", omit_mixed=False, hy2_action="pass", anytls_action="pass", omit_anytls=False, chain_action="pass", omit_chain=False, trojan_action="pass", omit_trojan=False, two_trojan_action="pass", omit_two_trojan=False, vless_action="pass", omit_vless=False, auto_action="pass", tuic_action="pass", mixed_subscription_action="pass", omit_mixed_subscription=False, managed_proxy_case="", managed_proxy_action="pass", omit_port_complement=False, omit_domain_regex=False, omit_xray_multilistener=False, omit_mihomo_sticky=False):
        shell = (ROOT / "scripts/native-cores.sh").read_text()
        checker = shell.split('python3 - "$REPORT" <<\'PY\'\n', 1)[1].split('\nPY\n', 1)[0]
        events = []
        for pkg, names in [("agent", SERVER), ("integration", INTEGRATION),
                           ("httpapi", [XRAY_FLEET, XRAY_FLEET + "/single_listeners",
                                        SINGBOX_FLEET])]:
            events.extend({"Package": "routeweaver/internal/" + pkg, "Test": name,
                           "Action": "pass"} for name in names)
        events.append({"Package": "routeweaver/internal/render",
                       "Test": "TestNativeRemoteRuleResourceDownloadRoute", "Action": "pass"})
        if not omit_xray_multilistener:
            events.append({"Package": "routeweaver/internal/httpapi",
                           "Test": XRAY_FLEET + "/multiple_listeners_on_one_instance", "Action": "pass"})
        for suffix in ("", "/26.3.27"):
            if omit_port_complement and suffix == "/26.3.27":
                continue
            events.append({"Package": "routeweaver/internal/render", "Test": PORT_COMPLEMENT + suffix, "Action": "pass"})
        for suffix in ("", "/26.10.31"):
            if omit_domain_regex and suffix == "/26.10.31":
                continue
            events.append({"Package": "routeweaver/internal/render", "Test": DOMAIN_REGEX + suffix, "Action": "pass"})
        copy = "TestNativeCopiedMultiListenerDeployment"
        for name in [
            copy, *(copy + "/" + core + suffix for core in ("xray", "sing-box")
                    for suffix in ("", "/direct", "/system_services")),
            "TestNativePublishedManagedXrayBatchRevocation", "TestNativePublishedManagedSingBoxBatchRevocation",
            "TestNativePublishedManagedXrayHTTPUsesSubscriptionCredentials", "TestNativePublishedManagedXraySOCKSUsesSubscriptionCredentials",
        ]:
            events.append({"Package": "routeweaver/internal/httpapi", "Test": name, "Action": "pass"})
        mixed_subscription = "TestNativePublishedSingBoxMixedUsesSubscriptionCredentials"
        if not omit_mixed_subscription:
            events.append({"Package": "routeweaver/internal/httpapi", "Test": mixed_subscription, "Action": mixed_subscription_action})
        for protocol in ("HTTP", "SOCKS"):
            action = managed_proxy_action if protocol == managed_proxy_case else "pass"
            if action != "omit":
                events.append({"Package": "routeweaver/internal/httpapi",
                               "Test": f"TestNativePublishedManagedSingBox{protocol}UsesSubscriptionCredentials",
                               "Action": action})
        socks4 = "TestNativeSingBoxSOCKS4ShareLinkRoundTrip"
        for suffix in ("", "/1.14.3/socks4", "/1.14.3/socks4a"):
            events.append({"Package": "routeweaver/internal/render", "Test": socks4 + suffix, "Action": "pass"})
        if "mihomo" in selected.split(",") and not omit_mihomo_sticky:
            events.append({"Package": "routeweaver/internal/integration",
                           "Test": "TestNativeMihomoStickySessionsKeepTargetOnOneProxy", "Action": "pass"})
        for client in ("auto-mihomo", "auto-sing-box", "sing-box-current"):
            action = auto_action if client in selected.split(",") else "skip"
            events.append({"Package": "routeweaver/internal/httpapi", "Test": CLIENT + "/" + client, "Action": action})
        for suffix in ("", "/roundtrip-and-stop"):
            events.append({"Package": "routeweaver/internal/integration",
                           "Test": "TestNativeTUICStreamRelayLoopback" + suffix, "Action": tuic_action})
        events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeHysteria2Loopback", "Action": hy2_action})
        if not omit_vless:
            events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeAnyTLSViaVLESSLoopback", "Action": vless_action})
        if not omit_two_trojan:
            events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeAnyTLSViaTwoTrojanLoopback", "Action": two_trojan_action})
        if not omit_trojan:
            events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeAnyTLSViaTrojanLoopback", "Action": trojan_action})
        if not omit_chain:
            events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeAnyTLSViaSOCKSLoopback", "Action": chain_action})
        if not omit_anytls:
            events.append({"Package": "routeweaver/internal/integration", "Test": "TestNativeAnyTLSLoopback", "Action": anytls_action})
        if not omit_mixed:
            events.extend({"Package": "routeweaver/internal/integration", "Test": MIXED + "/" + core,
                           "Action": mixed_action} for core in ("xray", "sing-box"))
        events.append({"Package": "routeweaver/internal/httpapi", "Test": CLIENT + "/mihomo", "Action": "pass"})
        if not omit:
            events.append({"Package": "routeweaver/internal/httpapi", "Test": CLIENT + "/sing-box", "Action": client_action})
        events.append({"Package": "routeweaver/internal/httpapi", "Test": DNS_CLIENT + "/mihomo", "Action": "pass"})
        if not omit_dns:
            events.append({"Package": "routeweaver/internal/httpapi", "Test": DNS_CLIENT + "/sing-box", "Action": dns_action if "sing-box" in selected.split(",") else "skip"})
        domain_cases = {
            "mihomo": ("mihomo-static-answer", "mihomo-exact", "mihomo-suffix"),
            "sing-box": ("sing-box-static-answer", "sing-box-exact", "sing-box-suffix",
                         "sing-box-keyword", "sing-box-regex", "sing-box-current-regex"),
            "xray": ("xray-static-answer", "xray-exact", "xray-suffix", "xray-keyword",
                     "xray-regex", "xray-historical-regex"),
        }
        for client in set(selected.split(",")) & set(domain_cases):
            if not omit_dns_domain:
                events.extend({"Package": "routeweaver/internal/httpapi", "Test": DOMAIN_DNS_CLIENT + "/" + case, "Action": "pass"}
                              for case in domain_cases[client])
        for client in ("mihomo", "sing-box"):
            for transport in ("https", "quic"):
                events.append({"Package": "routeweaver/internal/httpapi", "Test": f"{DNS_CLIENT}/{client}-{transport}",
                               "Action": "pass" if client in selected.split(",") else "skip"})
        with tempfile.TemporaryDirectory() as tmp:
            report = Path(tmp) / "events.jsonl"
            report.write_text("\n".join(map(json.dumps, events)))
            return subprocess.run(["python3", "-c", checker, str(report)],
                env=dict(os.environ, ROUTEWEAVER_NATIVE_STAGE="runtime",
                         ROUTEWEAVER_NATIVE_PROCESS_TESTS="xray,sing-box",
                         ROUTEWEAVER_CLIENT_PROCESS_TESTS=selected),
                capture_output=True, text=True, timeout=3)

    def test_xray_fleet_requires_multilistener_subtest(self):
        result = self.check(omit_xray_multilistener=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(XRAY_FLEET + "/multiple_listeners_on_one_instance", result.stderr)

    def test_port_complement_requires_26_3_27(self):
        result = self.check(omit_port_complement=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(PORT_COMPLEMENT + "/26.3.27", result.stderr)

    def test_domain_regex_requires_26_10_31(self):
        result = self.check(omit_domain_regex=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(DOMAIN_REGEX + "/26.10.31", result.stderr)

    def test_runtime_rejects_skipped_tuic_stream_relay(self):
        result = self.check(tuic_action="skip")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("TestNativeTUICStreamRelayLoopback", result.stderr)

    def test_hysteria2_runtime_cannot_be_skipped_or_fail(self):
        for action in ("skip", "fail"):
            self.assertNotEqual(self.check(hy2_action=action).returncode, 0)

    def test_mihomo_sticky_session_runtime_is_required_when_selected(self):
        result = self.check(omit_mihomo_sticky=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("TestNativeMihomoStickySessionsKeepTargetOnOneProxy", result.stderr)

    def test_anytls_runtime_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            self.assertNotEqual(self.check(anytls_action=action, omit_anytls=omit).returncode, 0)

    def test_anytls_chain_runtime_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            self.assertNotEqual(self.check(chain_action=action, omit_chain=omit).returncode, 0)

    def test_anytls_trojan_runtime_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            self.assertNotEqual(self.check(trojan_action=action, omit_trojan=omit).returncode, 0)

    def test_anytls_two_trojan_runtime_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            self.assertNotEqual(self.check(two_trojan_action=action, omit_two_trojan=omit).returncode, 0)

    def test_anytls_vless_runtime_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            self.assertNotEqual(self.check(vless_action=action, omit_vless=omit).returncode, 0)

    def test_both_clients_required(self):
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            with self.subTest(action=action, omit=omit):
                self.assertNotEqual(self.check(action, omit).returncode, 0)

    def test_selected_auto_clients_require_positive_traffic_results(self):
        selected = "mihomo,sing-box,auto-mihomo,auto-sing-box"
        result = self.check(selected=selected)
        self.assertEqual(result.returncode, 0, result.stderr)
        for action in ("skip", "fail"):
            result = self.check(selected=selected, auto_action=action)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(CLIENT + "/auto-mihomo", result.stderr)
            self.assertIn(CLIENT + "/auto-sing-box", result.stderr)

    def test_selected_dns_cases_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            with self.subTest(action=action, omit=omit):
                self.assertNotEqual(self.check(dns_action=action, omit_dns=omit).returncode, 0)

    def test_selected_domain_dns_cases_are_required(self):
        for selected in ("mihomo", "sing-box", "xray"):
            self.assertNotEqual(self.check(selected=selected, omit_dns_domain=True).returncode, 0)

    def test_invalid_selection_rejected(self):
        self.assertNotEqual(self.check(selected="unknown").returncode, 0)

    def test_explicit_partial_selection_does_not_claim_other_client(self):
        result = self.check(client_action="skip", selected="mihomo")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Client process selection passed: mihomo. Not requested: sing-box.", result.stdout)

    def test_selected_mixed_chains_missing_skipped_or_failed_reject(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            with self.subTest(action=action, omit=omit):
                self.assertNotEqual(self.check(mixed_action=action, omit_mixed=omit).returncode, 0)

    def test_mixed_subscription_requires_managed_singbox_result(self):
        for action, omit in [("skip", False), ("fail", False), ("pass", True)]:
            with self.subTest(action=action, omit=omit):
                result = self.check(mixed_subscription_action=action, omit_mixed_subscription=omit)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("TestNativePublishedSingBoxMixedUsesSubscriptionCredentials", result.stderr)

    def test_managed_proxy_requires_each_runtime_result(self):
        for protocol in ("HTTP", "SOCKS"):
            for action in ("skip", "fail", "omit"):
                with self.subTest(protocol=protocol, action=action):
                    result = self.check(managed_proxy_case=protocol, managed_proxy_action=action)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(f"TestNativePublishedManagedSingBox{protocol}UsesSubscriptionCredentials", result.stderr)

    def test_mixed_parser_and_process_are_selected(self):
        shell = (ROOT / "scripts/native-cores.sh").read_text()
        patterns = re.findall(r"-run '([^']+)'", shell)
        self.assertEqual(len(patterns), 2)
        self.assertIsNotNone(re.search(patterns[0], "TestNativeAnyTLSViaVLESSConfiguration"))
        self.assertIsNotNone(re.search(patterns[1], "TestNativeAnyTLSViaVLESSLoopback"))
        self.assertIsNotNone(re.search(patterns[0], "TestNativeAnyTLSViaTwoTrojanConfiguration"))
        self.assertIsNotNone(re.search(patterns[1], "TestNativeAnyTLSViaTwoTrojanLoopback"))
        self.assertIsNotNone(re.search(patterns[0], "TestNativeAnyTLSViaTrojanConfiguration"))
        self.assertIsNotNone(re.search(patterns[1], "TestNativeAnyTLSViaTrojanLoopback"))
        self.assertIsNotNone(re.search(patterns[0], "TestNativeAnyTLSViaSOCKSConfiguration"))
        self.assertIsNotNone(re.search(patterns[1], "TestNativeAnyTLSViaSOCKSLoopback"))
        self.assertIsNotNone(re.search(patterns[0], "TestNativeAnyTLSConfiguration"))
        self.assertIsNotNone(re.search(patterns[1], "TestNativeAnyTLSLoopback"))
        self.assertIsNotNone(re.search(patterns[0], "TestNativeMixedConnectorChain"))
        self.assertIsNotNone(re.search(patterns[1], MIXED))
        self.assertIsNotNone(re.search(patterns[1], "TestNativePublishedSingBoxMixedUsesSubscriptionCredentials"))
        self.assertIn("TestNativeMihomoStickySessionsKeepTargetOnOneProxy", shell)
        for protocol in ("HTTP", "SOCKS"):
            self.assertIsNotNone(re.search(patterns[1], f"TestNativePublishedManagedSingBox{protocol}UsesSubscriptionCredentials"))
        self.assertIn("('routeweaver/internal/render','TestNativeMixedConnectorChain')", shell)


if __name__ == "__main__":
    unittest.main()
