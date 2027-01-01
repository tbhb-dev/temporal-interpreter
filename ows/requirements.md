# Beyond the 1.1.0 CTK

Working checklist against the [DSL](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl.md), [task reference](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md) and [schema](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml). The DSL requires the twelve task types and recommends passing the kit. A check here denotes the narrow observed behavior only. This is a gap inventory, not an audit of every normative clause.

| Area | Evidence or open requirement |
| --- | --- |
| Document | Optional pinned draft 2020-12 structural validation of both strict corpora and supplemental fixtures. Open runtime admission, format enforcement, version negotiation, extensions and catalogs. |
| Task if | Supplemental false guard passes raw input with zero attempts. Open validation order for malformed inputs, export and flow interactions. |
| Input, output, export | Partial filters. Open workflow and task schema enforcement, validation errors, export to context and scoping. |
| Expressions | [Stream mutations, bounded guard inference and two jq differences](verification.md) tested. [Ten strict failures](strict.md) remain on unchanged cases. Open full jq equivalence, loose mode, descriptor and argument visibility, resource limits. |
| Call | HTTP and two OpenAPI operations simulated. Open actual protocol adapters, authorization, redirects, async, gRPC, messaging, functions and protocol-specific errors. |
| Do | Sequential nesting and same-scope jumps exercised. Open nested exit versus workflow end, illegal redirects and lifecycle cancellation. |
| Emit | Fake event returned. A keyed double suppressed a duplicate on SDK retry. Open broker acceptance, identity uniqueness across branches, redelivery and correlation. |
| For | One array and accumulator. Open while, variable shadowing, empty collections and errors. |
| Fork | Competing branches return one winner. A losing emit committed after close. Open general fault ordering, cancellation, settled effects and ordered joins. |
| Listen | No CTK scenario. One type filter and data projection survived forced rollover with a checkpoint. Open all, any, full one semantics, until, correlation, ordering, foreach and durable event consumption. |
| Raise | Inline error and instance path. Open reusable errors and full runtime error taxonomy. |
| Run | No CTK scenario. Unsupported by design in this host probe. Container, script, shell and child workflow backends require separate evaluation. |
| Set | Nested JSON construction tested. Open context and data schema combinations. |
| Switch | Ordered cases and defaults pass with delimiter-corrected predicates. Open invalid and multiple defaults. |
| Try | Static filter and named error tested. Supplemental count and [paired duration probes](verification.md#retry-duration-ambiguity). Open named policies, general timing, delay, backoff, jitter, conditional catches, failure flow. |
| Wait | No CTK scenario. One second SDK timer preserves input. Open ISO durations and interaction with cancellations, interrupts and deadlines. |
| Host | Open workflow and task status transitions, mandatory lifecycle CloudEvents, scheduling and start correlation, timeout interruption, suspension, resumption and cancellation. |
| Secrets | Open access scope and required authorization faults. No secret provider attached. |

The schema accepting a value does not establish that a runtime evaluates it correctly. Conversely the kit does not exercise every required task. Replay, activity redelivery and rollover are additional Temporal integration checks.
