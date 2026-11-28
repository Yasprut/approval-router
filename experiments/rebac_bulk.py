#!/usr/bin/env python3
"""Check whether candidate lookup returns a complete medium-sized result."""

import argparse
import json
import time

from rebac_spike import SPICEDB_SCHEMA, fga_model, fga_tuple, request, spicedb_object, spicedb_update, stream_results


COUNT = 240
RESOURCE_ID = "bulk__technical_owner"
PEOPLE = [f"bulk_{index:03d}" for index in range(COUNT)]


def run_openfga(base):
    store, _ = request(base, "/stores", {"name": f"spike-bulk-{int(time.time())}"})
    store_id = store["id"]
    model, _ = request(base, f"/stores/{store_id}/authorization-models", fga_model())
    model_id = model["authorization_model_id"]
    tuples = [fga_tuple(("role_binding", RESOURCE_ID, "assignee", "user", person, "")) for person in PEOPLE]
    for offset in range(0, COUNT, 50):
        request(base, f"/stores/{store_id}/write", {
            "authorization_model_id": model_id, "writes": {"tuple_keys": tuples[offset:offset + 50]}
        })
    response, elapsed = request(base, f"/stores/{store_id}/list-users", {
        "authorization_model_id": model_id,
        "object": {"type": "role_binding", "id": RESOURCE_ID},
        "relation": "assignee", "user_filters": [{"type": "user"}],
        "consistency": "HIGHER_CONSISTENCY"
    })
    actual = sorted(item["object"]["id"] for item in response.get("users", []))
    return {"engine": "OpenFGA", "written": COUNT, "returned": len(actual),
            "complete": actual == PEOPLE, "response_keys": sorted(response), "elapsed_ms": elapsed}


def run_spicedb(base, token):
    request(base, "/v1/schema/write", {"schema": SPICEDB_SCHEMA}, token)
    updates = [spicedb_update(("role_binding", RESOURCE_ID, "assignee", "user", person, "")) for person in PEOPLE]
    for offset in range(0, COUNT, 50):
        request(base, "/v1/relationships/write", {"updates": updates[offset:offset + 50]}, token)
    response, elapsed = request(base, "/v1/permissions/subjects", {
        "resource": spicedb_object("role_binding", RESOURCE_ID),
        "permission": "candidate", "subjectObjectType": "user", "consistency": {"fullyConsistent": True}
    }, token)
    actual = sorted(item["subject"]["subjectObjectId"] for item in stream_results(response))
    return {"engine": "SpiceDB", "written": COUNT, "returned": len(actual),
            "complete": actual == PEOPLE, "elapsed_ms": elapsed}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("engine", choices=["openfga", "spicedb"])
    parser.add_argument("--base", required=True)
    parser.add_argument("--token", default="")
    args = parser.parse_args()
    result = run_openfga(args.base) if args.engine == "openfga" else run_spicedb(args.base, args.token)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    if not result["complete"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
