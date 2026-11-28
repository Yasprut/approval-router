#!/usr/bin/env python3
"""Check that preparing a draft projection leaves published queries unchanged."""

import argparse
import json
from copy import deepcopy

from rebac_spike import DATA, SPICEDB_SCHEMA, binding_id, edges, fga_model, fga_tuple, request, spicedb_object, spicedb_update, stream_results


def draft_graph(graph, publication):
    draft = deepcopy(graph)
    removed = set(publication["remove_assignment_ids"])
    draft["assignments"] = [item for item in draft["assignments"] if item["id"] not in removed]
    for change in publication["set_resource_attributes"]:
        resource = next(item for item in draft["resources"] if item["id"] == change["resource_id"])
        resource.setdefault("attributes", {})[change["attribute"]] = change["value"]
    return draft


def create_fga_projection(base, graph, name, first_only=False):
    store, _ = request(base, "/stores", {"name": name})
    store_id = store["id"]
    model, _ = request(base, f"/stores/{store_id}/authorization-models", fga_model())
    model_id = model["authorization_model_id"]
    tuples = [fga_tuple(edge) for edge in edges(graph)]
    if first_only:
        tuples = tuples[:len(tuples) // 2]
    request(base, f"/stores/{store_id}/write", {
        "authorization_model_id": model_id,
        "writes": {"tuple_keys": tuples}
    })
    return store_id, model_id


def fga_candidates(base, store_id, model_id):
    response, _ = request(base, f"/stores/{store_id}/list-users", {
        "authorization_model_id": model_id,
        "object": {"type": "role_binding", "id": binding_id("pg143", "technical_owner")},
        "relation": "assignee", "user_filters": [{"type": "user"}],
        "consistency": "HIGHER_CONSISTENCY"
    })
    return sorted(item["object"]["id"] for item in response.get("users", []))


def run_openfga(base, graph, publication):
    published_store, published_model = create_fga_projection(base, graph, "spike-published")
    published_before = fga_candidates(base, published_store, published_model)
    draft_data = draft_graph(graph, publication)
    create_fga_projection(base, draft_data, "spike-abandoned-partial", first_only=True)
    published_after_failed_prepare = fga_candidates(base, published_store, published_model)
    draft_store, draft_model = create_fga_projection(base, draft_data, "spike-draft")
    draft = fga_candidates(base, draft_store, draft_model)
    published_after_draft = fga_candidates(base, published_store, published_model)
    return {"engine": "OpenFGA", "isolation": "separate stores",
            "published_before": published_before,
            "published_after_failed_prepare": published_after_failed_prepare,
            "draft": draft, "published_after_draft": published_after_draft}


def prefixed_edges(graph, prefix):
    for object_type, object_id, relation, subject_type, subject_id, subject_relation in edges(graph):
        yield object_type, prefix + object_id, relation, subject_type, prefix + subject_id, subject_relation


def spice_candidates(base, token, prefix):
    response, _ = request(base, "/v1/permissions/subjects", {
        "resource": spicedb_object("role_binding", prefix + binding_id("pg143", "technical_owner")),
        "permission": "candidate", "subjectObjectType": "user", "consistency": {"fullyConsistent": True}
    }, token)
    return sorted(subject_id[len(prefix):] for item in stream_results(response)
                  if (subject_id := item.get("subject", {}).get("subjectObjectId", item.get("subjectObjectId", ""))))


def run_spicedb(base, token, graph, publication):
    request(base, "/v1/schema/write", {"schema": SPICEDB_SCHEMA}, token)
    request(base, "/v1/relationships/write", {
        "updates": [spicedb_update(edge) for edge in prefixed_edges(graph, "published__")]
    }, token)
    published_before = spice_candidates(base, token, "published__")
    draft_data = draft_graph(graph, publication)
    partial = list(prefixed_edges(draft_data, "failed__"))
    request(base, "/v1/relationships/write", {
        "updates": [spicedb_update(edge) for edge in partial[:len(partial) // 2]]
    }, token)
    published_after_failed_prepare = spice_candidates(base, token, "published__")
    request(base, "/v1/relationships/write", {
        "updates": [spicedb_update(edge) for edge in prefixed_edges(draft_data, "draft__")]
    }, token)
    draft = spice_candidates(base, token, "draft__")
    published_after_draft = spice_candidates(base, token, "published__")
    return {"engine": "SpiceDB", "isolation": "version-prefixed object IDs",
            "published_before": published_before,
            "published_after_failed_prepare": published_after_failed_prepare,
            "draft": draft, "published_after_draft": published_after_draft}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("engine", choices=["openfga", "spicedb"])
    parser.add_argument("--base", required=True)
    parser.add_argument("--token", default="")
    args = parser.parse_args()
    graph = json.loads((DATA / "graph.json").read_text())
    publication = json.loads((DATA / "publication.json").read_text())
    result = run_openfga(args.base, graph, publication) if args.engine == "openfga" else run_spicedb(args.base, args.token, graph, publication)
    result["ok"] = (result["published_before"] == ["anna", "boris"] and result["draft"] == ["anna"]
                    and result["published_after_failed_prepare"] == ["anna", "boris"]
                    and result["published_after_draft"] == ["anna", "boris"])
    print(json.dumps(result, ensure_ascii=False, indent=2))
    if not result["ok"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
