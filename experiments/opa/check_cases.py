#!/usr/bin/env python3
"""Evaluate the same synthetic request variants with OPA's real Rego engine."""

import json
import subprocess
from pathlib import Path


HERE = Path(__file__).resolve().parent
CASES = {
    "it": ("it_modify", ["it_owner", "it_high_criticality"], ["technical_owner", "using_systems", "security"]),
    "it_missing_attribute": ("it_modify", ["it_owner"], ["technical_owner"]),
    "finance": ("finance_export", ["finance_owner", "finance_long_confidential_audit"], ["data_owner", "finance_control"]),
    "finance_short": ("finance_export", ["finance_owner"], ["data_owner"]),
    "warehouse": ("warehouse_operate", ["warehouse_owner", "warehouse_high_risk"], ["equipment_owner", "work_safety"]),
}


def evaluate(case):
    command = [
        "docker", "run", "--rm",
        "--mount", f"type=bind,src={HERE},dst=/work,readonly",
        "openpolicyagent/opa:1.20.2", "eval",
        "--data", "/work/policy.rego", "--data", "/work/data.json",
        "--input", f"/work/inputs/{case}.json", "--format", "raw",
        "data.approval.spike.decision",
    ]
    completed = subprocess.run(command, text=True, capture_output=True, check=True)
    return json.loads(completed.stdout)


def main():
    for name, (layout, policy_ids, positions) in CASES.items():
        decision = evaluate(name)
        actual_positions = [requirement["position"] for requirement in decision["requirements"]]
        passed = (decision["layout_ids"] == [layout] and decision["policy_ids"] == policy_ids
                  and actual_positions == positions)
        print(f"{name}: {'OK' if passed else 'FAIL'} {json.dumps(decision, ensure_ascii=False)}")
        if not passed:
            raise SystemExit(1)


if __name__ == "__main__":
    main()
