#!/usr/bin/env python3
"""Compare generic and snapshot-generated Rego on one typed catalog version."""

import json
import subprocess
import tempfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
CATALOG = ROOT / "internal/pbac/testdata/catalog.json"
FIXED_MODULE = ROOT / "internal/pbac/rego/policy.rego"
MARKER = "# Shared decision logic below is also used by the generated-module comparison.\n"

CASES = [
    ("it", "pg143", "modify_data", "normal", None),
    ("missing_attribute", "pg143-plain", "modify_data", "normal", None),
    ("finance_long", "payments", "export", "audit", 45),
    ("finance_short", "payments", "export", "audit", 15),
    ("warehouse", "forklift", "operate", "normal", None),
    ("explicit_exception", "pg143", "modify_data", "audit", None),
    ("ambiguous_layout", "pg143", "modify_data", "conflict", None),
    ("no_policy", "pg143", "read_data", "normal", None),
    ("unplaced", "pg143", "read_data", "unplaced", None),
]


def expression(condition):
    value = json.dumps(condition["value"], ensure_ascii=False)
    kind = condition["kind"]
    if kind == "category_eq":
        return f"input.view.resource.category_id == {value}"
    if kind == "resource_eq":
        return f"input.view.resource.id == {value}"
    if kind == "access_eq":
        return f"input.request.access == {value}"
    if kind == "resource_attr_eq":
        attribute = json.dumps(condition["attribute"], ensure_ascii=False)
        return f"object.get(input.view.resource.attributes, {attribute}, null) == {value}"
    if kind == "duration_gt":
        return f"input.request.duration_days > {value}"
    if kind == "purpose_eq":
        return f"input.request.purpose == {value}"
    raise ValueError(f"unknown condition kind: {kind}")


def generated_module(catalog):
    source = FIXED_MODULE.read_text()
    common = source.split(MARKER, 1)[1]
    conditions = {
        json.dumps(condition, sort_keys=True, ensure_ascii=False): condition
        for item in catalog["layouts"] + catalog["policies"]
        for condition in item["conditions"]
    }
    generated = ["package approval.router", "import rego.v1", ""]
    for key in sorted(conditions):
        generated.append(
            "matches(condition) if {\n"
            f"    condition == {key}\n"
            f"    {expression(conditions[key])}\n"
            "}\n"
        )
    return "\n".join(generated) + MARKER + common


def evaluate(directory, module, input_path):
    command = [
        "docker", "run", "--rm",
        "--mount", f"type=bind,src={directory},dst=/work,readonly",
        "openpolicyagent/opa:1.20.2", "eval", "--format", "raw",
        "--data", f"/work/{module}", "--input", f"/work/{input_path}",
        "data.approval.router.decision",
    ]
    result = subprocess.run(command, capture_output=True, text=True, check=True)
    return json.loads(result.stdout)


def main():
    catalog = json.loads(CATALOG.read_text())
    generated = generated_module(catalog)
    with tempfile.TemporaryDirectory(prefix="rebac-pbac-compare-") as temp:
        directory = Path(temp)
        (directory / "fixed.rego").write_text(FIXED_MODULE.read_text())
        (directory / "generated.rego").write_text(generated)
        for name, resource_id, access, purpose, duration in CASES:
            resource = next(item for item in catalog["resources"] if item["id"] == resource_id)
            view = {
                "resource": {"id": resource_id, "category_id": resource["category_id"], "attributes": resource.get("attributes")},
                "layouts": catalog["layouts"], "policies": catalog["policies"],
            }
            payload = {"view": view, "request": {"resource_id": resource_id, "access": access,
                                                  "purpose": purpose, "duration_days": duration}}
            input_path = f"{name}.json"
            (directory / input_path).write_text(json.dumps(payload))
            fixed = evaluate(directory, "fixed.rego", input_path)
            compiled = evaluate(directory, "generated.rego", input_path)
            if fixed != compiled:
                raise SystemExit(f"{name}: decisions differ\nfixed={fixed}\ngenerated={compiled}")
            print(f"{name}: OK ({fixed['layout_status']}, {len(fixed['requirements'])} tasks)")
    print(f"fixed module: {FIXED_MODULE.read_text().count(chr(10))} lines; generated module: {generated.count(chr(10))} lines")


if __name__ == "__main__":
    main()
