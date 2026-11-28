#!/usr/bin/env python3
"""Build an explicit testing variant; never write to a running catalog.

Input can be the saved draft response or the original example. The saved input
is kept separately by the operator. Known experimental rules are retained with
the opt-in purpose user-redis; their original values remain in that backup.
"""
import argparse
import copy
import json
from pathlib import Path


def condition(kind, value, attribute=None):
    result = {"kind": kind, "value": value}
    if attribute:
        result["attribute"] = attribute
    return result


def task(id, position, role, mode="any_one"):
    return {"id": id, "position": position, "source": "target", "role_id": role,
            "mode": mode, "replacement_template_id": "deputies-first"}


def extend(original):
    graph = copy.deepcopy(original.get("graph", original))
    graph["policy_semantics_version"] = 4
    policies = {p["id"]: p for p in graph["policies"]}
    layouts = {p["id"]: p for p in graph["layouts"]}
    resources = {p["id"]: p for p in graph["resources"]}
    category = next(c for c in graph["categories"] if c["id"] == "database")
    if not any(a["id"] == "dbms" for a in category["attributes"]):
        category["attributes"].append({"id": "dbms", "name": "СУБД (учебный справочник)",
                                       "kind": "string", "restrict_values": True,
                                       "values": [{"id": "postgresql", "name": "PostgreSQL"},
                                                  {"id": "redis", "name": "Redis"}]})
    # Fill only previously absent explicit attributes; keep operator values.
    for resource in graph["resources"]:
        if resource["category_id"] == "database":
            attributes = resource.setdefault("attributes", {})
            attributes.setdefault("dbms", "redis" if resource["parent_id"] == "redis" else "postgresql")
    resources["redis-sessions"]["attributes"].setdefault("environment", "production")
    resources["redis-sessions"]["attributes"].setdefault("criticality", "high")
    resources["redis-sessions"]["attributes"].setdefault("contains_pii", False)

    # Keep the operator's edited read rule as a separate opt-in local example.
    read = policies["db_read"]
    if read["tasks"] != [task("db_read-owner", "db-owner", "technical_owner")]:
        saved = copy.deepcopy(read)
        saved.update(id="demo-user-read", name="Учебное чтение: сохранённый эксперимент оператора")
        saved["conditions"] = [condition("resource_eq", "redis-sessions"),
                               condition("access_eq", "db_read"), condition("purpose_eq", "user-redis")]
        for index, entry in enumerate(saved["tasks"]):
            entry["id"] = "demo-user-read-task-" + str(index)
        graph["policies"].append(saved)
        read["tasks"] = [task("db_read-owner", "db-owner", "technical_owner")]
    redis_layout = layouts.get("layout-f426fc1637da13c6")
    if redis_layout:
        redis_layout["conditions"] = [condition("resource_eq", "redis-sessions")]
        redis_layout["replaces_layout_ids"] = ["db-standard", "db-production"]
        redis_layout["name"] = "Redis Sessions · частные учебные согласования"
        for id in ["policy-bd074f0f3a54a872", "policy-0861a0a2112e9ea5"]:
            if id in policies:
                policies[id]["conditions"].append(condition("purpose_eq", "user-redis"))
    platform_test = policies.get("policy-72d669a429c1f603")
    if platform_test:
        layouts["platform"]["positions"].append({"id": "platform-local-test", "kind": "parallel", "name": "Частный контроль платформы"})
        for entry in platform_test["tasks"]:
            entry["position"] = "platform-local-test"

    before = ["db-owner", "platform-owner", "service-owner", "storage-owner", "data-owner",
              "common-finance-owner", "warehouse-owner", "equipment-owner", "fleet-owner", "db-consumers"]
    after = ["db-controls", "platform-controls", "service-controls", "storage-controls",
             "data-controls", "finance-controls", "warehouse-finance", "equipment-controls",
             "fleet-finance", "db-review"]
    graph["common_stages"] = [
        {"id": "common-owner", "name": "Ответственные целевого ресурса", "kind": "parallel", "phase": "before_local"},
        {"id": "common-consumers", "name": "Владельцы использующих систем", "kind": "reverse_uses_sequence", "phase": "before_local"},
        {"id": "common-controls", "name": "Обязательные проверки ИБ и контроля", "kind": "parallel", "phase": "after_local"},
        {"id": "common-duration-review", "name": "Бизнес-владелец: длительный доступ", "kind": "parallel", "phase": "after_local"},
    ]
    policies["financial-owner"]["tasks"][0]["position"] = "common-finance-owner"
    common = set(before + after)
    for layout in graph["layouts"]:
        layout["positions"] = [p for p in layout["positions"] if p["id"] not in common]
    for policy in graph["policies"]:
        if policy.get("tasks") and all(t["position"] in common for t in policy["tasks"]):
            policy["protected"] = True
            for entry in policy["tasks"]:
                old = entry["position"]
                entry["position"] = ("common-consumers" if old == "db-consumers" else
                                     "common-duration-review" if old == "db-review" else
                                     "common-owner" if old in before else "common-controls")
    policies["orders-audit-exception"]["exception_reason"] = "Учебный аудит Orders: исключается только контроль ПДн при чтении с целью audit; владелец и остальные проверки сохраняются."
    graph["policies"].append({"id": "demo-db-long-security", "name": "Общий контроль ИБ: БД дольше 30 дней",
                              "protected": True, "resource_scope": {"root_id": "databases", "mode": "subtree", "include_root": False},
                              "conditions": [condition("category_eq", "database"), condition("duration_gt", 30)],
                              "tasks": [task("demo-db-long-security-task", "common-controls", "security_reviewer")]})

    def bind(resource, role, subject, kind="person"):
        id = "demo-bind-" + resource + "-" + role
        if not any(a["resource_id"] == resource and a["role_id"] == role for a in graph["assignments"]):
            graph["assignments"].append({"id": id, "resource_id": resource, "role_id": role, "subject_kind": kind, "subject_id": subject})

    bind("redis-sessions", "technical_owner", "team-service-redis-sessions", "group")
    bind("redis-sessions", "business_owner", "app-olga")
    bind("redis-sessions", "data_owner", "team-service-redis-sessions", "group")
    bind("redis-sessions", "department_head", "db-lead")
    for id, name, parent, dbms, owned in [
        ("demo-redis-empty", "Учебный Redis · пустая локальная схема", "redis", "redis", True),
        ("demo-redis-pii", "Учебный Redis · персональные данные", "redis", "redis", True),
        ("demo-redis-unowned", "Учебный Redis · без владельца", "redis", "redis", False),
        ("demo-pg-local", "Учебный PostgreSQL · собственная проверка", "pg-dev", "postgresql", True),
    ]:
        graph["resources"].append({"id": id, "name": name, "category_id": "database", "parent_id": parent,
                                   "requestable": True, "attributes": {"dbms": dbms, "environment": "development",
                                     "criticality": "low", "contains_pii": id == "demo-redis-pii"}})
        if owned:
            bind(id, "technical_owner", "anna")
        bind(id, "business_owner", "app-olga")
        bind(id, "security_reviewer", "security-mina")
        bind(id, "privacy_reviewer", "privacy")
    # Existing BDs need explicit security assignments for the new duration rule.
    for resource in graph["resources"]:
        if resource["category_id"] == "database":
            bind(resource["id"], "security_reviewer", "security-mina")
            bind(resource["id"], "business_owner", "app-olga")
    for id in ["demo-redis-empty", "demo-redis-pii", "demo-redis-unowned", "demo-pg-local"]:
        layout_id = "demo-layout-" + id
        positions = [{"id": "demo-pg-private", "name": "Частная проверка PostgreSQL", "kind": "parallel"}] if id == "demo-pg-local" else []
        graph["layouts"].append({"id": layout_id, "name": resources.get(id, {}).get("name", id) + " · локальная схема",
                                  "conditions": [condition("resource_eq", id)], "positions": positions,
                                  "replaces_layout_ids": ["db-standard", "db-production"]})
    graph["policies"].append({"id": "demo-pg-private", "name": "PostgreSQL: частная проверка бизнес-владельца",
                              "conditions": [condition("resource_eq", "demo-pg-local")],
                              "tasks": [task("demo-pg-private-task", "demo-pg-private", "business_owner")]})
    return graph


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    result = extend(json.loads(args.input.read_text()))
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print({key: len(result[key]) for key in ["resources", "policies", "layouts", "common_stages", "assignments"]})


if __name__ == "__main__":
    main()
