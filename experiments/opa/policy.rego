package approval.spike

import rego.v1

# A fixed technical vocabulary interprets policies entered through the UI.
# The business rules themselves are data, not handwritten Rego modules.
matches(condition) if {
    condition.kind == "category_eq"
    input.resource.category_id == condition.value
}

matches(condition) if {
    condition.kind == "access_eq"
    input.request.access == condition.value
}

matches(condition) if {
    condition.kind == "resource_attr_eq"
    object.get(input.resource.attributes, condition.attribute, null) == condition.value
}

matches(condition) if {
    condition.kind == "duration_gt"
    input.request.duration_days > condition.value
}

matches(condition) if {
    condition.kind == "purpose_eq"
    input.request.purpose == condition.value
}

layout_matches(layout) if {
    every condition in layout.conditions {
        matches(condition)
    }
}

policy_matches(policy) if {
    every condition in policy.conditions {
        matches(condition)
    }
}

layout_ids := [layout.id |
    layout := data.spike.layouts[_]
    layout_matches(layout)
]

policy_ids := [policy.id |
    policy := data.spike.policies[_]
    policy_matches(policy)
]

requirements := [requirement |
    policy := data.spike.policies[_]
    policy_matches(policy)
    task := policy.tasks[_]
    requirement := {
        "policy_id": policy.id,
        "position": task.position,
        "source": task.source,
        "role_id": task.role_id,
        "mode": task.mode
    }
]

decision := {
    "layout_ids": layout_ids,
    "policy_ids": policy_ids,
    "requirements": requirements
}
