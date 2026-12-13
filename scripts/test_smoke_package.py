"""Static and receipt invariants for scripts/smoke-package.py."""
import ast
import builtins
import importlib.util
from pathlib import Path
import sys
import unittest

SCRIPT = Path(__file__).with_name("smoke-package.py")


class SmokePackageTests(unittest.TestCase):
    def test_module_imports_cleanly_and_smoke_has_no_undefined_names(self):
        script_dir = str(SCRIPT.parent)
        added = script_dir not in sys.path
        if added:
            sys.path.insert(0, script_dir)
        try:
            spec = importlib.util.spec_from_file_location("smoke_package", SCRIPT)
            module = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(module)
        finally:
            if added:
                sys.path.remove(script_dir)

        tree = ast.parse(SCRIPT.read_text(), filename=str(SCRIPT))
        module_names = set(dir(builtins))
        for node in tree.body:
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
                module_names.add(node.name)
            elif isinstance(node, ast.Import):
                for alias in node.names:
                    module_names.add(alias.asname or alias.name.split(".")[0])
            elif isinstance(node, ast.ImportFrom):
                for alias in node.names:
                    module_names.add(alias.asname or alias.name)
            elif isinstance(node, ast.Assign):
                for target in node.targets:
                    if isinstance(target, ast.Name):
                        module_names.add(target.id)

        smoke_fn = next(
            node for node in tree.body
            if isinstance(node, ast.FunctionDef) and node.name == "smoke"
        )
        defined = set(module_names)
        defined.update(arg.arg for arg in smoke_fn.args.args)
        used = set()
        for node in ast.walk(smoke_fn):
            if isinstance(node, ast.Name):
                if isinstance(node.ctx, ast.Store):
                    defined.add(node.id)
                elif isinstance(node.ctx, ast.Load):
                    used.add(node.id)
            elif isinstance(node, ast.ExceptHandler) and node.name:
                defined.add(node.name)

        undefined = sorted(used - defined)
        self.assertEqual(undefined, [], f"Undefined names in smoke(): {undefined}")
        self.assertNotIn("offline-maintenance", SCRIPT.read_text())


if __name__ == "__main__":
    unittest.main()
