#!/usr/bin/env python3
"""Compare fixed Rego plus rule data with generated Rego on the same requests."""

import json
import subprocess
import tempfile
from pathlib import Path


HERE = Path(__file__).resolve().parent
CASES = ["it", "it_missing_attribute", "finance", "finance_short", "warehouse", "it_read_without_policy"]


def expression(condition):
    kind = condition["kind"]
    value = json.dumps(condition["value"], ensure_ascii=False)
    if kind == "category_eq":
        return f"input.resource.category_id == {value}"
    if kind == "access_eq":
        return f"input.request.access == {value}"
    if kind == "resource_attr_eq":
        attribute = json.dumps(condition["attribute"], ensure_ascii=False)
        return f"object.get(input.resource.attributes, {attribute}, null) == {value}"
    if kind == "duration_gt":
        return f"input.request.duration_days > {value}"
    if kind == "purpose_eq":
        return f"input.request.purpose == {value}"
    raise ValueError(f"unknown condition kind: {kind}")


def rule(head, conditions):
    checks = "\n".join(f"    {expression(condition)}" for condition in conditions)
    return f"{head} if {{\n{checks}\n}}\n"


def generate(data):
    lines = ["package approval.generated", "import rego.v1", ""]
    for layout in data["spike"]["layouts"]:
        lines.append(rule(f"layout_ids_set contains {json.dumps(layout['id'])}", layout["conditions"]))
    for policy in data["spike"]["policies"]:
        lines.append(rule(f"policy_ids_set contains {json.dumps(policy['id'])}", policy["conditions"]))
        for task in policy["tasks"]:
            requirement = {"policy_id": policy["id"], "position": task["position"], "source": task["source"],
                           "role_id": task["role_id"], "mode": task["mode"]}
            lines.append(rule(f"requirements_set contains {json.dumps(requirement, ensure_ascii=False)}",
                              policy["conditions"]))
    lines.extend([
        "layout_ids := sort([id | id := layout_ids_set[_]])",
        "policy_ids := sort([id | id := policy_ids_set[_]])",
        "requirements := sort([item | item := requirements_set[_]])",
        "decision := {\"layout_ids\": layout_ids, \"policy_ids\": policy_ids, \"requirements\": requirements}",
    ])
    return "\n".join(lines) + "\n"


def evaluate(case, generated_dir, generated):
    command = ["docker", "run", "--rm", "--mount", f"type=bind,src={HERE},dst=/work,readonly",
               "--mount", f"type=bind,src={generated_dir},dst=/generated,readonly",
               "openpolicyagent/opa:1.20.2", "eval", "--format", "raw",
               "--input", f"/work/inputs/{case}.json"]
    if generated:
        command += ["--data", "/generated/generated.rego", "data.approval.generated.decision"]
    else:
        command += ["--data", "/work/policy.rego", "--data", "/work/data.json", "data.approval.spike.decision"]
    completed = subprocess.run(command, text=True, capture_output=True, check=True)
    return json.loads(completed.stdout)


def canonical(decision):
    return {"layout_ids": sorted(decision["layout_ids"]),
            "policy_ids": sorted(decision["policy_ids"]),
            "requirements": sorted(decision["requirements"], key=lambda task: json.dumps(task, sort_keys=True))}


def main():
    data = json.loads((HERE / "data.json").read_text())
    with tempfile.TemporaryDirectory(prefix="approval-rego-") as directory:
        generated = generate(data)
        (Path(directory) / "generated.rego").write_text(generated)
        for case in CASES:
            fixed = evaluate(case, directory, False)
            compiled = evaluate(case, directory, True)
            ok = canonical(fixed) == canonical(compiled)
            print(f"{case}: {'OK' if ok else 'FAIL'} layouts={fixed['layout_ids']} policies={fixed['policy_ids']}")
            if not ok:
                raise SystemExit(1)
        print(f"fixed Rego: {(HERE / 'policy.rego').read_text().count(chr(10))} lines; "
              f"generated Rego: {generated.count(chr(10))} lines")


if __name__ == "__main__":
    main()
