#!/usr/bin/env python3
"""Show that overlapping rows are visible instead of silently selecting one."""

import json
import subprocess
import tempfile
from pathlib import Path


HERE = Path(__file__).resolve().parent


def main():
    data = json.loads((HERE / "data.json").read_text())
    data["spike"]["layouts"].append({
        "id": "general_db", "conditions": [{"kind": "category_eq", "value": "db_instance"}],
        "positions": ["technical_owner", "security"],
    })
    with tempfile.TemporaryDirectory(prefix="approval-layout-") as directory:
        (Path(directory) / "data.json").write_text(json.dumps(data))
        command = [
            "docker", "run", "--rm",
            "--mount", f"type=bind,src={HERE},dst=/work,readonly",
            "--mount", f"type=bind,src={directory},dst=/variant,readonly",
            "openpolicyagent/opa:1.20.2", "eval",
            "--data", "/work/policy.rego", "--data", "/variant/data.json",
            "--input", "/work/inputs/it.json", "--format", "raw",
            "data.approval.spike.decision",
        ]
        completed = subprocess.run(command, text=True, capture_output=True, check=True)
        decision = json.loads(completed.stdout)
    ids = sorted(decision["layout_ids"])
    print(json.dumps({"matching_layout_ids": ids, "matching_policy_ids": decision["policy_ids"]}, indent=2))
    if ids != ["general_db", "it_modify"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
