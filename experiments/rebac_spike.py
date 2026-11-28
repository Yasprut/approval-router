#!/usr/bin/env python3
"""Run the same synthetic relationship checks against local ReBAC servers.

This is an experiment driver, not application code. It uses only Python's
standard library and the fixtures in testdata/spike.
"""

import argparse
import base64
import json
import time
import urllib.error
import urllib.request
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
DATA = ROOT / "testdata" / "spike"


def request(base, path, payload, token=None):
    headers = {"content-type": "application/json"}
    if token:
        headers["authorization"] = f"Bearer {token}"
    body = json.dumps(payload).encode("utf-8")
    http_request = urllib.request.Request(base + path, body, headers, method="POST")
    started = time.perf_counter()
    try:
        with urllib.request.urlopen(http_request, timeout=20) as response:
            raw = response.read().decode("utf-8")
    except urllib.error.HTTPError as error:
        detail = error.read().decode("utf-8")
        raise RuntimeError(f"{path}: HTTP {error.code}: {detail}") from error
    elapsed_ms = round((time.perf_counter() - started) * 1000, 2)
    if not raw.strip():
        return {}, elapsed_ms
    # SpiceDB's JSON gateway sends one JSON object per streaming response.
    lines = [json.loads(line) for line in raw.splitlines()]
    return (lines[0] if len(lines) == 1 else lines), elapsed_ms


def binding_id(resource_id, role_id):
    resource = base64.urlsafe_b64encode(resource_id.encode("utf-8")).decode("ascii").rstrip("=")
    role = base64.urlsafe_b64encode(role_id.encode("utf-8")).decode("ascii").rstrip("=")
    return f"{len(resource)}_{resource}{role}"


def edges(graph):
    result = []
    for resource in graph["resources"]:
        if resource.get("parent_id"):
            result.append(("resource", resource["id"], "parent", "resource", resource["parent_id"], ""))
    for membership in graph["memberships"]:
        result.append(("group", membership["group_id"], "member", "user", membership["person_id"], ""))
    for assignment in graph["assignments"]:
        subject_relation = "member" if assignment["subject_kind"] == "group" else ""
        subject_type = "group" if subject_relation else "user"
        result.append(("role_binding", binding_id(assignment["resource_id"], assignment["role_id"]),
                       "assignee", subject_type, assignment["subject_id"], subject_relation))
    for use in graph["uses"]:
        result.append(("resource", use["consumer_id"], "uses", "resource", use["provider_id"], ""))
    for replacement in graph["replacements"]:
        result.append(("user", replacement["person_id"], "delegate", "user", replacement["replacement_person_id"], ""))
    return result


def fga_relation(allowed):
    return {"this": {}}, {"directly_related_user_types": allowed}


def fga_model():
    user_delegate, user_delegate_meta = fga_relation([{"type": "user"}])
    group_member, group_member_meta = fga_relation([{"type": "user"}])
    assignee, assignee_meta = fga_relation([{"type": "user"}, {"type": "group", "relation": "member"}])
    resource_parent, parent_meta = fga_relation([{"type": "resource"}])
    resource_uses, uses_meta = fga_relation([{"type": "resource"}])
    return {
        "schema_version": "1.1",
        "type_definitions": [
            {"type": "user", "relations": {"delegate": user_delegate},
             "metadata": {"relations": {"delegate": user_delegate_meta}}},
            {"type": "group", "relations": {"member": group_member},
             "metadata": {"relations": {"member": group_member_meta}}},
            {"type": "role_binding", "relations": {"assignee": assignee},
             "metadata": {"relations": {"assignee": assignee_meta}}},
            {"type": "resource", "relations": {"parent": resource_parent, "uses": resource_uses},
             "metadata": {"relations": {"parent": parent_meta, "uses": uses_meta}}},
        ],
    }


def fga_tuple(edge):
    object_type, object_id, relation, subject_type, subject_id, subject_relation = edge
    subject = f"{subject_type}:{subject_id}"
    if subject_relation:
        subject += f"#{subject_relation}"
    return {"object": f"{object_type}:{object_id}", "relation": relation, "user": subject}


def explain_role_paths(graph, check, read_relation):
    """Reconstruct the fixture's one-hop group paths from recorded tuples."""
    assignment_ids = {(item["resource_id"], item["role_id"], item["subject_kind"], item["subject_id"]): item["id"]
                      for item in graph["assignments"]}
    membership_ids = {(item["group_id"], item["person_id"]): item["id"] for item in graph["memberships"]}
    paths = {}
    calls = 1
    for subject_type, subject_id, subject_relation in read_relation(
            "role_binding", binding_id(check["resource_id"], check["role_id"]), "assignee"):
        subject_kind = "person" if subject_type == "user" else subject_type
        assignment_id = assignment_ids.get((check["resource_id"], check["role_id"], subject_kind, subject_id))
        if not assignment_id:
            raise RuntimeError(f"projection contains an assignment missing from the catalog: {subject_type}:{subject_id}")
        if subject_type == "user":
            paths.setdefault(subject_id, []).append([assignment_id])
        elif subject_type == "group" and subject_relation == "member":
            calls += 1
            for member_type, person_id, _ in read_relation("group", subject_id, "member"):
                membership_id = membership_ids.get((subject_id, person_id))
                if member_type != "user" or not membership_id:
                    raise RuntimeError(f"projection contains a membership missing from the catalog: {subject_id}/{person_id}")
                paths.setdefault(person_id, []).append([assignment_id, membership_id])
        else:
            raise RuntimeError(f"unexpected assignee relation: {subject_type}:{subject_id}#{subject_relation}")
    return {person_id: sorted(person_paths) for person_id, person_paths in sorted(paths.items())}, calls


def expected_paths(check):
    return {person["person_id"]: sorted(person["paths"]) for person in check["people"]}


def fga_read_relation(base, store_id, object_type, object_id, relation):
    response, _ = request(base, f"/stores/{store_id}/read", {
        "tuple_key": {"object": f"{object_type}:{object_id}", "relation": relation}
    })
    if response.get("continuation_token"):
        raise RuntimeError("OpenFGA Read returned a partial page")
    subjects = []
    for item in response.get("tuples", []):
        subject_type, rest = item["key"]["user"].split(":", 1)
        subject_id, _, subject_relation = rest.partition("#")
        subjects.append((subject_type, subject_id, subject_relation))
    return subjects


def run_openfga(base, graph, expected):
    store, _ = request(base, "/stores", {"name": f"approvalrouter-spike-{int(time.time())}"})
    store_id = store["id"]
    model, _ = request(base, f"/stores/{store_id}/authorization-models", fga_model())
    model_id = model["authorization_model_id"]
    tuples = [fga_tuple(edge) for edge in edges(graph)]
    request(base, f"/stores/{store_id}/write", {
        "authorization_model_id": model_id, "writes": {"tuple_keys": tuples}
    })
    results = {"engine": "OpenFGA", "store_id": store_id, "model_id": model_id, "checks": []}
    for check in expected["role_candidates"]:
        body = {"authorization_model_id": model_id,
                "object": {"type": "role_binding", "id": binding_id(check["resource_id"], check["role_id"])},
                "relation": "assignee", "user_filters": [{"type": "user"}],
                "consistency": "HIGHER_CONSISTENCY"}
        response, elapsed = request(base, f"/stores/{store_id}/list-users", body)
        users = sorted(item["object"]["id"] for item in response.get("users", []) if "object" in item)
        wanted = sorted(person["person_id"] for person in check["people"])
        results["checks"].append({"query": f"role {check['resource_id']}/{check['role_id']}",
                                   "actual": users, "expected": wanted, "ok": users == wanted, "elapsed_ms": elapsed})
    for check in expected["reverse_uses"]:
        body = {"authorization_model_id": model_id, "type": "resource", "relation": "uses",
                "user": "resource:" + check["provider_id"], "consistency": "HIGHER_CONSISTENCY"}
        response, elapsed = request(base, f"/stores/{store_id}/list-objects", body)
        actual = sorted(value.split(":", 1)[1] for value in response.get("objects", []))
        wanted = sorted(check["consumer_ids_in_catalog_order"])
        results["checks"].append({"query": f"reverse uses {check['provider_id']}",
                                   "actual": actual, "expected": wanted, "ok": actual == wanted, "elapsed_ms": elapsed})
    for check in expected["replacements"]:
        body = {"authorization_model_id": model_id,
                "object": {"type": "user", "id": check["person_id"]},
                "relation": "delegate", "user_filters": [{"type": "user"}],
                "consistency": "HIGHER_CONSISTENCY"}
        response, elapsed = request(base, f"/stores/{store_id}/list-users", body)
        actual = sorted(item["object"]["id"] for item in response.get("users", []) if "object" in item)
        wanted = sorted(check["replacement_person_ids"])
        results["checks"].append({"query": f"replacement {check['person_id']}/{check['kind']}",
                                   "actual": actual, "expected": wanted, "ok": actual == wanted, "elapsed_ms": elapsed})
    provenance_check = expected["role_candidates"][0]
    paths, calls = explain_role_paths(graph, provenance_check,
                                     lambda object_type, object_id, relation:
                                     fga_read_relation(base, store_id, object_type, object_id, relation))
    results["provenance"] = {"actual": paths, "expected": expected_paths(provenance_check),
                             "ok": paths == expected_paths(provenance_check), "extra_read_calls": calls}
    return results


SPICEDB_SCHEMA = """
definition user {
  relation delegate: user
}
definition group {
  relation member: user
}
definition role_binding {
  relation assignee: user | group#member
  permission candidate = assignee
}
definition resource {
  relation parent: resource
  relation uses: resource
}
"""


def spicedb_object(object_type, object_id):
    return {"objectType": object_type, "objectId": object_id}


def spicedb_subject(subject_type, subject_id, subject_relation=""):
    subject = {"object": spicedb_object(subject_type, subject_id)}
    if subject_relation:
        subject["optionalRelation"] = subject_relation
    return subject


def spicedb_update(edge):
    object_type, object_id, relation, subject_type, subject_id, subject_relation = edge
    return {"operation": "OPERATION_TOUCH", "relationship": {
        "resource": spicedb_object(object_type, object_id), "relation": relation,
        "subject": spicedb_subject(subject_type, subject_id, subject_relation)
    }}


def spicedb_read_relation(base, token, object_type, object_id, relation):
    response, _ = request(base, "/v1/relationships/read", {
        "relationshipFilter": {"resourceType": object_type, "optionalResourceId": object_id,
                               "optionalRelation": relation},
        "consistency": {"fullyConsistent": True}
    }, token)
    subjects = []
    for item in stream_results(response):
        subject = item["relationship"]["subject"]
        subjects.append((subject["object"]["objectType"], subject["object"]["objectId"],
                         subject.get("optionalRelation", "")))
    return subjects


def stream_results(response):
    if isinstance(response, dict):
        response = [response]
    for item in response:
        if "error" in item:
            raise RuntimeError(f"SpiceDB stream error: {item['error']}")
        yield item.get("result", item)


def run_spicedb(base, token, graph, expected):
    request(base, "/v1/schema/write", {"schema": SPICEDB_SCHEMA}, token)
    request(base, "/v1/relationships/write", {"updates": [spicedb_update(edge) for edge in edges(graph)]}, token)
    results = {"engine": "SpiceDB", "checks": []}
    for check in expected["role_candidates"]:
        body = {"resource": spicedb_object("role_binding", binding_id(check["resource_id"], check["role_id"])),
                "permission": "candidate", "subjectObjectType": "user", "consistency": {"fullyConsistent": True}}
        response, elapsed = request(base, "/v1/permissions/subjects", body, token)
        users = sorted(user_id for item in stream_results(response)
                       if (user_id := item.get("subject", {}).get("subjectObjectId", item.get("subjectObjectId", ""))))
        wanted = sorted(person["person_id"] for person in check["people"])
        results["checks"].append({"query": f"role {check['resource_id']}/{check['role_id']}",
                                   "actual": users, "expected": wanted, "ok": users == wanted, "elapsed_ms": elapsed})
    for check in expected["reverse_uses"]:
        body = {"resourceObjectType": "resource", "permission": "uses",
                "subject": spicedb_subject("resource", check["provider_id"]),
                "consistency": {"fullyConsistent": True}}
        response, elapsed = request(base, "/v1/permissions/resources", body, token)
        actual = sorted(item["resourceObjectId"] for item in stream_results(response))
        wanted = sorted(check["consumer_ids_in_catalog_order"])
        results["checks"].append({"query": f"reverse uses {check['provider_id']}",
                                   "actual": actual, "expected": wanted, "ok": actual == wanted, "elapsed_ms": elapsed})
    for check in expected["replacements"]:
        body = {"resource": spicedb_object("user", check["person_id"]),
                "permission": "delegate", "subjectObjectType": "user", "consistency": {"fullyConsistent": True}}
        response, elapsed = request(base, "/v1/permissions/subjects", body, token)
        actual = sorted(user_id for item in stream_results(response)
                        if (user_id := item.get("subject", {}).get("subjectObjectId", item.get("subjectObjectId", ""))))
        wanted = sorted(check["replacement_person_ids"])
        results["checks"].append({"query": f"replacement {check['person_id']}/{check['kind']}",
                                   "actual": actual, "expected": wanted, "ok": actual == wanted, "elapsed_ms": elapsed})
    provenance_check = expected["role_candidates"][0]
    paths, calls = explain_role_paths(graph, provenance_check,
                                     lambda object_type, object_id, relation:
                                     spicedb_read_relation(base, token, object_type, object_id, relation))
    results["provenance"] = {"actual": paths, "expected": expected_paths(provenance_check),
                             "ok": paths == expected_paths(provenance_check), "extra_read_calls": calls}
    return results


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("engine", choices=["openfga", "spicedb"])
    parser.add_argument("--base", required=True, help="HTTP API root, e.g. http://127.0.0.1:18080")
    parser.add_argument("--token", default="", help="SpiceDB local preshared key")
    args = parser.parse_args()
    graph = json.loads((DATA / "graph.json").read_text())
    expected = json.loads((DATA / "expected.json").read_text())
    if args.engine == "openfga":
        result = run_openfga(args.base, graph, expected)
    else:
        result = run_spicedb(args.base, args.token, graph, expected)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    if any(not check["ok"] for check in result["checks"]) or not result["provenance"]["ok"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
