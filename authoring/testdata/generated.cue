package trial

import "example.org/policy"

#Shared: policy.#Wait & {
    on: {"💡"?: string, expired: "escalte"}
}
steps: {
    for name in ["review", "retry"] {
        "\(name)": #Shared
    }
    escalate: {}
}
