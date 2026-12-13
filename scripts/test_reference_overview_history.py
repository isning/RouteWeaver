"""Unit tests for scripts/reference-overview-history.py setup summary handling."""
import importlib.util
from pathlib import Path
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("reference-overview-history.py")
spec = importlib.util.spec_from_file_location("reference_overview_history", SCRIPT)
overview = importlib.util.module_from_spec(spec)
spec.loader.exec_module(overview)


class ReferenceOverviewHistoryTests(unittest.TestCase):
    def test_summarize_setup_handles_empty_samples(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            nested = root / "private"
            nested.mkdir()
            (nested / "state.db").write_bytes(b"12345")
            (root / "extra.bin").write_bytes(b"abcdefg")

            summary = overview.summarize_setup("accounts", 0.125, [], root)
            self.assertEqual(summary, {
                "kind": "accounts",
                "elapsed_seconds": 0.125,
                "max_rss_kib": 0,
                "sampled_cpu_seconds": 0,
                "owned_data_bytes": 12,
            })

    def test_summarize_setup_uses_samples_when_present(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            samples = [
                {"rss_kib": 100, "cpu_seconds": 0.1, "owned_data_bytes": 50},
                {"rss_kib": 250, "cpu_seconds": 0.4, "owned_data_bytes": 120},
                {"rss_kib": 180, "cpu_seconds": 0.6, "owned_data_bytes": 180},
            ]
            summary = overview.summarize_setup("history", 1.5, samples, root)
            self.assertEqual(summary, {
                "kind": "history",
                "elapsed_seconds": 1.5,
                "max_rss_kib": 250,
                "sampled_cpu_seconds": 0.6,
                "owned_data_bytes": 180,
            })


if __name__ == "__main__":
    unittest.main()
