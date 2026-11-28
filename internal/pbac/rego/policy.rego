package approval.router

import rego.v1

resource_attributes := input.view.resource.attributes if {
    is_object(input.view.resource.attributes)
} else := {}

# This module is fixed. Layouts and business policies are supplied with each
# pinned catalog version as input.view, never loaded into mutable shared data.
matches(condition) if {
    condition.kind == "category_eq"
    input.view.resource.category_id == condition.value
}

matches(condition) if {
    condition.kind == "resource_eq"
    input.view.resource.id == condition.value
}

matches(condition) if {
    condition.kind == "access_eq"
    input.request.access == condition.value
}

matches(condition) if {
    condition.kind == "resource_attr_eq"
    object.get(resource_attributes, condition.attribute, null) == condition.value
}

matches(condition) if {
    condition.kind == "duration_gt"
    input.request.duration_days > condition.value
}

matches(condition) if {
    condition.kind == "purpose_eq"
    input.request.purpose == condition.value
}

matches(condition) if {
    condition.kind == "access_in"
    input.request.access in condition.value
}
matches(condition) if {
    condition.kind == "purpose_in"
    input.request.purpose in condition.value
}
matches(condition) if {
    condition.kind == "duration_gte"
    is_number(input.request.duration_days)
    input.request.duration_days >= condition.value
}
matches(condition) if {
    condition.kind == "duration_lte"
    is_number(input.request.duration_days)
    input.request.duration_days <= condition.value
}
matches(condition) if {
    condition.kind == "resource_attr_in"
    object.get(resource_attributes, condition.attribute, null) in condition.value
}
matches(condition) if {
    condition.kind == "resource_attr_gte"
    value := object.get(resource_attributes, condition.attribute, null)
    is_number(value)
    value >= condition.value
}
matches(condition) if {
    condition.kind == "resource_attr_lte"
    value := object.get(resource_attributes, condition.attribute, null)
    is_number(value)
    value <= condition.value
}
matches(condition) if {
    condition.kind == "resource_attr_present"
    object.get(resource_attributes, condition.attribute, null) != null
}
matches(condition) if {
    condition.kind == "resource_attr_absent"
    object.get(resource_attributes, condition.attribute, null) == null
}

# Shared decision logic below is also used by the generated-module comparison.
failure_reason(condition) := "attribute_missing" if {
    startswith(condition.kind,"resource_attr_")
    condition.kind != "resource_attr_absent"
    input.view.resource.attributes == null
} else := "attribute_missing" if {
    startswith(condition.kind,"resource_attr_")
    condition.kind != "resource_attr_absent"
    object.get(resource_attributes, condition.attribute, null) == null
} else := "condition_false"

failed_conditions(item) := [failure |
    some index
    condition := item.conditions[index]
    not matches(condition)
    failure := {"index": index, "kind": condition.kind, "reason": failure_reason(condition)}
]

has_failed_condition(item) if {
    condition := item.conditions[_]
    not matches(condition)
}

in_scope_root(scope) if { input.view.resource.id == scope.root_id }
in_scope_root(scope) if { scope.root_id in object.get(input.view.resource, "ancestor_ids", []) }

excluded_scope_branch(scope) if {
    id := object.get(scope, "excluded_subtree_ids", [])[_]
    input.view.resource.id == id
}
excluded_scope_branch(scope) if {
    id := object.get(scope, "excluded_subtree_ids", [])[_]
    id in object.get(input.view.resource, "ancestor_ids", [])
}

# This is the single scope predicate for full, brief and potential evaluations.
# Root inclusion is explicit in both modes; an empty selection matches nothing.
scope_reason(item) := "outside_root" if {
    scope := object.get(item, "resource_scope", null)
    scope != null
    not in_scope_root(scope)
} else := "root_excluded" if {
    scope := object.get(item, "resource_scope", null)
    scope != null
    input.view.resource.id == scope.root_id
    not scope.include_root
} else := "not_selected" if {
    scope := object.get(item, "resource_scope", null)
    scope != null
    scope.mode == "selected"
    input.view.resource.id != scope.root_id
    not input.view.resource.id in object.get(scope, "selected_resource_ids", [])
} else := "resource_excluded" if {
    scope := object.get(item, "resource_scope", null)
    scope != null
    input.view.resource.id in object.get(scope, "excluded_resource_ids", [])
} else := "branch_excluded" if {
    scope := object.get(item, "resource_scope", null)
    scope != null
    excluded_scope_branch(scope)
} else := ""

applies(item) if {
    not has_failed_condition(item)
    scope_reason(item) == ""
}

layout_matches(layout) if {
    object.get(input.view, "policy_semantics_version", 1) < 6
    applies(layout)
}
layout_matches(layout) if {
    object.get(input.view, "policy_semantics_version", 1) >= 6
    overrides := object.get(input.view.resource, "access_layout_ids", {})
    layout.id == object.get(overrides, input.request.access, object.get(input.view.resource, "layout_id", ""))
}

matched_layout_ids := sort([layout.id |
    layout := input.view.layouts[_]
    layout_matches(layout)
])

replaced_layout(id) if {
    object.get(input.view, "policy_semantics_version", 1) < 6
    layout := input.view.layouts[_]
    layout.id in matched_layout_ids
    id in layout.replaces_layout_ids
}

remaining_layout_ids := sort([id |
    id := matched_layout_ids[_]
    not replaced_layout(id)
])

default selected_layout_id := ""
selected_layout_id := remaining_layout_ids[0] if {
    count(remaining_layout_ids) == 1
}

layout_status := "selected" if {
    count(remaining_layout_ids) == 1
} else := "no_layout" if {
    count(remaining_layout_ids) == 0
} else := "ambiguous"

matched_policy_ids := sort([policy.id |
    policy := input.view.policies[_]
    applies(policy)
])

excluded_task_ids := sort({id |
    policy := input.view.policies[_]
    applies(policy)
    id := policy.exclude_task_ids[_]
    target_policy := input.view.policies[_]
    applies(target_policy)
    target_task := target_policy.tasks[_]
    target_task.id == id
    # Protected tasks can only be removed by explicit, validated exceptions.
    not object.get(target_policy, "protected", false)
} | {id |
    policy := input.view.policies[_]
    applies(policy)
    object.get(policy, "exception_reason", "") != ""
    id := policy.exclude_task_ids[_]
    target_policy := input.view.policies[_]
    applies(target_policy)
    object.get(target_policy, "protected", false)
    target_task := target_policy.tasks[_]
    target_task.id == id
})

requirements := sort([requirement |
    policy := input.view.policies[_]
    applies(policy)
    task := policy.tasks[_]
    not task.id in excluded_task_ids
    requirement := {
        "id": task.id,
        "policy_id": policy.id,
        "position": task.position,
        "source": task.source,
        "role_id": task.role_id,
        "mode": task.mode,
        "replacement_template_id": object.get(task, "replacement_template_id", ""),
    }
])

local_position_ids := [position.id |
    layout := input.view.layouts[_]
    layout.id == selected_layout_id
    position := layout.positions[_]
]

selected_position_ids := array.concat(local_position_ids, [stage.id | stage := object.get(input.view, "common_stages", [])[_]])

unplaced_task_ids := sort([task.id |
    selected_layout_id != ""
    task := requirements[_]
    not task.position in selected_position_ids
])

layout_checks := sort([check |
    layout := input.view.layouts[_]
    check := {"layout_id": layout.id, "failed_conditions": failed_conditions(layout)}
])

policy_checks := sort([check |
    policy := input.view.policies[_]
    check := {"policy_id": policy.id, "failed_conditions": failed_conditions(policy), "scope_reason": scope_reason(policy)}
])

core_decision := {
    "layout_status": layout_status,
    "matched_layout_ids": matched_layout_ids,
    "selected_layout_id": selected_layout_id,
    "matched_policy_ids": matched_policy_ids,
    "excluded_task_ids": excluded_task_ids,
    "requirements": requirements,
    "unplaced_task_ids": unplaced_task_ids,
}

decision := object.union(core_decision, {
    "layout_checks": layout_checks,
    "policy_checks": policy_checks,
})

# Potential scope uses the same static predicates. Dynamic request fields are
# deliberately reported as unknown, not evaluated using an invented request.
static_failed(item) if {
    condition := item.conditions[_]
    not startswith(condition.kind,"duration_")
    not startswith(condition.kind,"purpose_")
    not matches(condition)
}
potential_policy_ids := sort([policy.id |
    policy := input.view.policies[_]
    not static_failed(policy)
    scope_reason(policy) == ""
])
