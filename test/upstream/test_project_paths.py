import json
from pathlib import Path
import tempfile
import unittest

import run_v2


class ProjectPaths(unittest.TestCase):
    def test_explicit_inclusion(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pkg = root / "packages/tool"
            project = pkg / "examples"
            project.mkdir(parents=True)
            (root / "tsconfig.json").write_text(json.dumps({
                "compilerOptions": {"paths": {"lib": ["lib.ts"], "keep": ["base.ts"]}}
            }))
            (project / "tsconfig.json").write_text("// extension view\n" + json.dumps({
                "extends": "../../../tsconfig.json",
                "include": ["../test/view.test.ts", "./extensions/**/*"],
                "compilerOptions": {"paths": {"lib": ["./view.ts"], "keep": ["../../../base.ts"]}}
            }))
            self.assertEqual(run_v2.project_overrides(pkg), {
                "view.test.ts": {"lib": [str(project / "view.ts")]}
            })


if __name__ == "__main__":
    unittest.main()
