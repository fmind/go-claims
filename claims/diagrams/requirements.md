# Requirements

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Claim Requirements

Metadata:

- Modules: 6
- Claims: 27
- Dependencies: 27

```mermaid
requirementDiagram
  direction LR
  accTitle: Claim Requirements
  accDescr: Claim specifications grouped by module and connected by verified requirement dependencies.
  element "Architecture" {
    type: "module"
    docref: "../architecture.md"
  }
  element "Lifecycle" {
    type: "module"
    docref: "../lifecycle.md"
  }
  element "Privacy" {
    type: "module"
    docref: "../privacy.md"
  }
  element "Reporting" {
    type: "module"
    docref: "../reporting.md"
  }
  element "Security" {
    type: "module"
    docref: "../security.md"
  }
  element "Diagram Views" {
    type: "module"
    docref: "../views.md"
  }
  requirement "ARCH-BOUNDARIES" {
    id: "ARCH-BOUNDARIES"
    text: "CLI, Go toolchain, and storage boundaries enforce contracts"
    verifymethod: test
  }
  requirement "ARCH-LAYERS" {
    id: "ARCH-LAYERS"
    text: "Packages follow a one-way stdlib-only layer DAG"
    verifymethod: test
  }
  requirement "ARCH-PKG-POLICY" {
    id: "ARCH-PKG-POLICY"
    text: "Package checks reject layer violations, forbidden deps, and external imports"
    verifymethod: test
  }
  requirement "LIFE-CASE-GUARD" {
    id: "LIFE-CASE-GUARD"
    text: "Parameterized claims reject evidence recorded on the parent handle"
    verifymethod: test
  }
  requirement "LIFE-CASES" {
    id: "LIFE-CASES"
    text: "Parameterized cases roll up worst-case status precedence"
    verifymethod: test
  }
  requirement "LIFE-PARALLEL" {
    id: "LIFE-PARALLEL"
    text: "Parallel claim tests isolate collectors cleanly under race detection"
    verifymethod: test
  }
  requirement "LIFE-STATES" {
    id: "LIFE-STATES"
    text: "Claim statuses fold deterministically into counts and open items"
    verifymethod: test
  }
  requirement "LIFE-STEPS" {
    id: "LIFE-STEPS"
    text: "Nested steps, notes, and records emit structured evidence"
    verifymethod: test
  }
  requirement "LIFE-TODO" {
    id: "LIFE-TODO"
    text: "Planned todo claims enforce expected failure until promoted"
    verifymethod: test
  }
  requirement "PRIV-REDACT" {
    id: "PRIV-REDACT"
    text: "Secrets, host paths, comments, and unsafe Unicode stay scrubbed"
    verifymethod: test
  }
  requirement "PRIV-TRANSIENT" {
    id: "PRIV-TRANSIENT"
    text: "Transient secrets scrub failure reasons, sibling params, and panics"
    verifymethod: test
  }
  requirement "RPT-DETERM" {
    id: "RPT-DETERM"
    text: "Generated reports stay byte-identical across shuffled test runs"
    verifymethod: test
  }
  requirement "RPT-DIFF" {
    id: "RPT-DIFF"
    text: "Semantic diff reports claim and diagram deltas offline"
    verifymethod: test
  }
  requirement "RPT-MULTIPKG" {
    id: "RPT-MULTIPKG"
    text: "Cross-package test streams aggregate cleanly without TestMain"
    verifymethod: test
  }
  requirement "RPT-PAIRED" {
    id: "RPT-PAIRED"
    text: "Generate writes paired Markdown and JSON while check detects drift"
    verifymethod: test
  }
  requirement "RPT-PREVIEW" {
    id: "RPT-PREVIEW"
    text: "Preview skips disk writes and JSON-only mode omits Markdown"
    verifymethod: test
  }
  requirement "RPT-PRUNE" {
    id: "RPT-PRUNE"
    text: "Regeneration prunes removed modules while preserving unowned files"
    verifymethod: test
  }
  requirement "SEC-CONFINE" {
    id: "SEC-CONFINE"
    text: "Storage stays confined via os.Root and rejects tampering"
    verifymethod: test
  }
  requirement "SEC-HYGIENE" {
    id: "SEC-HYGIENE"
    text: "Hygiene gates reject outer testing.T bypasses and unclaimed tests"
    verifymethod: test
  }
  requirement "SEC-MARKDOWN" {
    id: "SEC-MARKDOWN"
    text: "Markdown neutralizes active HTML, links, and renderer fences"
    verifymethod: test
  }
  requirement "SEC-PARTIAL" {
    id: "SEC-PARTIAL"
    text: "Filtered or partial runs fail closed without modifying claims"
    verifymethod: test
  }
  requirement "VIEW-ENTITY-REL" {
    id: "VIEW-ENTITY-REL"
    text: "Entity descriptors verify keys and render accurate foreign-key cardinality"
    verifymethod: test
  }
  requirement "VIEW-GROUNDED" {
    id: "VIEW-GROUNDED"
    text: "Diagrams include only passing implemented claims"
    verifymethod: test
  }
  requirement "VIEW-HTTPSEQ" {
    id: "VIEW-HTTPSEQ"
    text: "Sequences and httpseq adapters capture HTTP flows and enforce bounds"
    verifymethod: test
  }
  requirement "VIEW-REQUIRES" {
    id: "VIEW-REQUIRES"
    text: "Spec.Requires validates claim DAGs and emits requirements diagrams"
    verifymethod: test
  }
  requirement "VIEW-SDK" {
    id: "VIEW-SDK"
    text: "Authoring structs enforce slug, ID, and parameter invariants"
    verifymethod: test
  }
  requirement "VIEW-STATES" {
    id: "VIEW-STATES"
    text: "State machines verify terminal exits, unreached states, and closed sets"
    verifymethod: test
  }
  "Architecture" - contains -> "ARCH-BOUNDARIES"
  "Architecture" - contains -> "ARCH-LAYERS"
  "Architecture" - contains -> "ARCH-PKG-POLICY"
  "Lifecycle" - contains -> "LIFE-CASE-GUARD"
  "Lifecycle" - contains -> "LIFE-CASES"
  "Lifecycle" - contains -> "LIFE-PARALLEL"
  "Lifecycle" - contains -> "LIFE-STATES"
  "Lifecycle" - contains -> "LIFE-STEPS"
  "Lifecycle" - contains -> "LIFE-TODO"
  "Privacy" - contains -> "PRIV-REDACT"
  "Privacy" - contains -> "PRIV-TRANSIENT"
  "Reporting" - contains -> "RPT-DETERM"
  "Reporting" - contains -> "RPT-DIFF"
  "Reporting" - contains -> "RPT-MULTIPKG"
  "Reporting" - contains -> "RPT-PAIRED"
  "Reporting" - contains -> "RPT-PREVIEW"
  "Reporting" - contains -> "RPT-PRUNE"
  "Security" - contains -> "SEC-CONFINE"
  "Security" - contains -> "SEC-HYGIENE"
  "Security" - contains -> "SEC-MARKDOWN"
  "Security" - contains -> "SEC-PARTIAL"
  "Diagram Views" - contains -> "VIEW-ENTITY-REL"
  "Diagram Views" - contains -> "VIEW-GROUNDED"
  "Diagram Views" - contains -> "VIEW-HTTPSEQ"
  "Diagram Views" - contains -> "VIEW-REQUIRES"
  "Diagram Views" - contains -> "VIEW-SDK"
  "Diagram Views" - contains -> "VIEW-STATES"
  "ARCH-LAYERS" - derives -> "ARCH-PKG-POLICY"
  "LIFE-CASE-GUARD" - derives -> "LIFE-CASES"
  "LIFE-CASES" - derives -> "LIFE-STATES"
  "LIFE-PARALLEL" - derives -> "LIFE-STEPS"
  "LIFE-TODO" - derives -> "LIFE-STATES"
  "PRIV-TRANSIENT" - derives -> "PRIV-REDACT"
  "RPT-DETERM" - derives -> "RPT-PAIRED"
  "RPT-DIFF" - derives -> "RPT-PAIRED"
  "RPT-MULTIPKG" - derives -> "RPT-PAIRED"
  "RPT-PAIRED" - derives -> "ARCH-BOUNDARIES"
  "RPT-PAIRED" - derives -> "LIFE-STATES"
  "RPT-PAIRED" - derives -> "PRIV-REDACT"
  "RPT-PREVIEW" - derives -> "RPT-PAIRED"
  "RPT-PRUNE" - derives -> "RPT-PAIRED"
  "RPT-PRUNE" - derives -> "SEC-CONFINE"
  "SEC-CONFINE" - derives -> "ARCH-BOUNDARIES"
  "SEC-HYGIENE" - derives -> "SEC-PARTIAL"
  "SEC-MARKDOWN" - derives -> "PRIV-REDACT"
  "SEC-PARTIAL" - derives -> "ARCH-BOUNDARIES"
  "VIEW-ENTITY-REL" - derives -> "VIEW-GROUNDED"
  "VIEW-GROUNDED" - derives -> "LIFE-STATES"
  "VIEW-HTTPSEQ" - derives -> "PRIV-REDACT"
  "VIEW-HTTPSEQ" - derives -> "VIEW-GROUNDED"
  "VIEW-REQUIRES" - derives -> "LIFE-STATES"
  "VIEW-REQUIRES" - derives -> "RPT-PAIRED"
  "VIEW-REQUIRES" - derives -> "VIEW-SDK"
  "VIEW-STATES" - derives -> "VIEW-GROUNDED"
```

| Status        | Claim                                                                                                                            | Module                             | Title                                                                        | Requires                                                                                                                                                                                                                                                                                                                            | Required by                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| ------------- | -------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------- | ---------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [implemented] | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts)                  | [Architecture](../architecture.md) | CLI, Go toolchain, and storage boundaries enforce contracts                  |                                                                                                                                                                                                                                                                                                                                     | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [SEC-CONFINE](../security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering), [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims)                                                                                                                                                                                                                                                                                                                            |
| [implemented] | [ARCH-LAYERS](../architecture.md#arch-layers-packages-follow-a-one-way-stdlib-only-layer-dag)                                    | [Architecture](../architecture.md) | Packages follow a one-way stdlib-only layer DAG                              | [ARCH-PKG-POLICY](../architecture.md#arch-pkg-policy-package-checks-reject-layer-violations-forbidden-deps-and-external-imports)                                                                                                                                                                                                    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [ARCH-PKG-POLICY](../architecture.md#arch-pkg-policy-package-checks-reject-layer-violations-forbidden-deps-and-external-imports) | [Architecture](../architecture.md) | Package checks reject layer violations, forbidden deps, and external imports |                                                                                                                                                                                                                                                                                                                                     | [ARCH-LAYERS](../architecture.md#arch-layers-packages-follow-a-one-way-stdlib-only-layer-dag)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| [implemented] | [LIFE-CASE-GUARD](../lifecycle.md#life-case-guard-parameterized-claims-reject-evidence-recorded-on-the-parent-handle)            | [Lifecycle](../lifecycle.md)       | Parameterized claims reject evidence recorded on the parent handle           | [LIFE-CASES](../lifecycle.md#life-cases-parameterized-cases-roll-up-worst-case-status-precedence)                                                                                                                                                                                                                                   |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [LIFE-CASES](../lifecycle.md#life-cases-parameterized-cases-roll-up-worst-case-status-precedence)                                | [Lifecycle](../lifecycle.md)       | Parameterized cases roll up worst-case status precedence                     | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)                                                                                                                                                                                                                         | [LIFE-CASE-GUARD](../lifecycle.md#life-case-guard-parameterized-claims-reject-evidence-recorded-on-the-parent-handle)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| [implemented] | [LIFE-PARALLEL](../lifecycle.md#life-parallel-parallel-claim-tests-isolate-collectors-cleanly-under-race-detection)              | [Lifecycle](../lifecycle.md)       | Parallel claim tests isolate collectors cleanly under race detection         | [LIFE-STEPS](../lifecycle.md#life-steps-nested-steps-notes-and-records-emit-structured-evidence)                                                                                                                                                                                                                                    |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)                      | [Lifecycle](../lifecycle.md)       | Claim statuses fold deterministically into counts and open items             |                                                                                                                                                                                                                                                                                                                                     | [LIFE-CASES](../lifecycle.md#life-cases-parameterized-cases-roll-up-worst-case-status-precedence), [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted), [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [VIEW-GROUNDED](../views.md#view-grounded-diagrams-include-only-passing-implemented-claims), [VIEW-REQUIRES](../views.md#view-requires-specrequires-validates-claim-dags-and-emits-requirements-diagrams)                                                                                                                      |
| [implemented] | [LIFE-STEPS](../lifecycle.md#life-steps-nested-steps-notes-and-records-emit-structured-evidence)                                 | [Lifecycle](../lifecycle.md)       | Nested steps, notes, and records emit structured evidence                    |                                                                                                                                                                                                                                                                                                                                     | [LIFE-PARALLEL](../lifecycle.md#life-parallel-parallel-claim-tests-isolate-collectors-cleanly-under-race-detection)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| [implemented] | [LIFE-TODO](../lifecycle.md#life-todo-planned-todo-claims-enforce-expected-failure-until-promoted)                               | [Lifecycle](../lifecycle.md)       | Planned todo claims enforce expected failure until promoted                  | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)                            | [Privacy](../privacy.md)           | Secrets, host paths, comments, and unsafe Unicode stay scrubbed              |                                                                                                                                                                                                                                                                                                                                     | [PRIV-TRANSIENT](../privacy.md#priv-transient-transient-secrets-scrub-failure-reasons-sibling-params-and-panics), [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [SEC-MARKDOWN](../security.md#sec-markdown-markdown-neutralizes-active-html-links-and-renderer-fences), [VIEW-HTTPSEQ](../views.md#view-httpseq-sequences-and-httpseq-adapters-capture-http-flows-and-enforce-bounds)                                                                                                                                                                                               |
| [implemented] | [PRIV-TRANSIENT](../privacy.md#priv-transient-transient-secrets-scrub-failure-reasons-sibling-params-and-panics)                 | [Privacy](../privacy.md)           | Transient secrets scrub failure reasons, sibling params, and panics          | [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)                                                                                                                                                                                                                               |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [RPT-DETERM](../reporting.md#rpt-determ-generated-reports-stay-byte-identical-across-shuffled-test-runs)                         | [Reporting](../reporting.md)       | Generated reports stay byte-identical across shuffled test runs              | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [RPT-DIFF](../reporting.md#rpt-diff-semantic-diff-reports-claim-and-diagram-deltas-offline)                                      | [Reporting](../reporting.md)       | Semantic diff reports claim and diagram deltas offline                       | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [RPT-MULTIPKG](../reporting.md#rpt-multipkg-cross-package-test-streams-aggregate-cleanly-without-testmain)                       | [Reporting](../reporting.md)       | Cross-package test streams aggregate cleanly without TestMain                | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)                      | [Reporting](../reporting.md)       | Generate writes paired Markdown and JSON while check detects drift           | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts), [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items), [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed) | [RPT-DETERM](../reporting.md#rpt-determ-generated-reports-stay-byte-identical-across-shuffled-test-runs), [RPT-DIFF](../reporting.md#rpt-diff-semantic-diff-reports-claim-and-diagram-deltas-offline), [RPT-MULTIPKG](../reporting.md#rpt-multipkg-cross-package-test-streams-aggregate-cleanly-without-testmain), [RPT-PREVIEW](../reporting.md#rpt-preview-preview-skips-disk-writes-and-json-only-mode-omits-markdown), [RPT-PRUNE](../reporting.md#rpt-prune-regeneration-prunes-removed-modules-while-preserving-unowned-files), [VIEW-REQUIRES](../views.md#view-requires-specrequires-validates-claim-dags-and-emits-requirements-diagrams) |
| [implemented] | [RPT-PREVIEW](../reporting.md#rpt-preview-preview-skips-disk-writes-and-json-only-mode-omits-markdown)                           | [Reporting](../reporting.md)       | Preview skips disk writes and JSON-only mode omits Markdown                  | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift)                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [RPT-PRUNE](../reporting.md#rpt-prune-regeneration-prunes-removed-modules-while-preserving-unowned-files)                        | [Reporting](../reporting.md)       | Regeneration prunes removed modules while preserving unowned files           | [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [SEC-CONFINE](../security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering)                                                                                                                      |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [SEC-CONFINE](../security.md#sec-confine-storage-stays-confined-via-osroot-and-rejects-tampering)                                | [Security](../security.md)         | Storage stays confined via os.Root and rejects tampering                     | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts)                                                                                                                                                                                                                     | [RPT-PRUNE](../reporting.md#rpt-prune-regeneration-prunes-removed-modules-while-preserving-unowned-files)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| [implemented] | [SEC-HYGIENE](../security.md#sec-hygiene-hygiene-gates-reject-outer-testingt-bypasses-and-unclaimed-tests)                       | [Security](../security.md)         | Hygiene gates reject outer testing.T bypasses and unclaimed tests            | [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims)                                                                                                                                                                                                                             |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [SEC-MARKDOWN](../security.md#sec-markdown-markdown-neutralizes-active-html-links-and-renderer-fences)                           | [Security](../security.md)         | Markdown neutralizes active HTML, links, and renderer fences                 | [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)                                                                                                                                                                                                                               |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [SEC-PARTIAL](../security.md#sec-partial-filtered-or-partial-runs-fail-closed-without-modifying-claims)                          | [Security](../security.md)         | Filtered or partial runs fail closed without modifying claims                | [ARCH-BOUNDARIES](../architecture.md#arch-boundaries-cli-go-toolchain-and-storage-boundaries-enforce-contracts)                                                                                                                                                                                                                     | [SEC-HYGIENE](../security.md#sec-hygiene-hygiene-gates-reject-outer-testingt-bypasses-and-unclaimed-tests)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| [implemented] | [VIEW-ENTITY-REL](../views.md#view-entity-rel-entity-descriptors-verify-keys-and-render-accurate-foreign-key-cardinality)        | [Diagram Views](../views.md)       | Entity descriptors verify keys and render accurate foreign-key cardinality   | [VIEW-GROUNDED](../views.md#view-grounded-diagrams-include-only-passing-implemented-claims)                                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [VIEW-GROUNDED](../views.md#view-grounded-diagrams-include-only-passing-implemented-claims)                                      | [Diagram Views](../views.md)       | Diagrams include only passing implemented claims                             | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items)                                                                                                                                                                                                                         | [VIEW-ENTITY-REL](../views.md#view-entity-rel-entity-descriptors-verify-keys-and-render-accurate-foreign-key-cardinality), [VIEW-HTTPSEQ](../views.md#view-httpseq-sequences-and-httpseq-adapters-capture-http-flows-and-enforce-bounds), [VIEW-STATES](../views.md#view-states-state-machines-verify-terminal-exits-unreached-states-and-closed-sets)                                                                                                                                                                                                                                                                                             |
| [implemented] | [VIEW-HTTPSEQ](../views.md#view-httpseq-sequences-and-httpseq-adapters-capture-http-flows-and-enforce-bounds)                    | [Diagram Views](../views.md)       | Sequences and httpseq adapters capture HTTP flows and enforce bounds         | [PRIV-REDACT](../privacy.md#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed), [VIEW-GROUNDED](../views.md#view-grounded-diagrams-include-only-passing-implemented-claims)                                                                                                                                  |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [VIEW-REQUIRES](../views.md#view-requires-specrequires-validates-claim-dags-and-emits-requirements-diagrams)                     | [Diagram Views](../views.md)       | Spec.Requires validates claim DAGs and emits requirements diagrams           | [LIFE-STATES](../lifecycle.md#life-states-claim-statuses-fold-deterministically-into-counts-and-open-items), [RPT-PAIRED](../reporting.md#rpt-paired-generate-writes-paired-markdown-and-json-while-check-detects-drift), [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants)               |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| [implemented] | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants)                                      | [Diagram Views](../views.md)       | Authoring structs enforce slug, ID, and parameter invariants                 |                                                                                                                                                                                                                                                                                                                                     | [VIEW-REQUIRES](../views.md#view-requires-specrequires-validates-claim-dags-and-emits-requirements-diagrams)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| [implemented] | [VIEW-STATES](../views.md#view-states-state-machines-verify-terminal-exits-unreached-states-and-closed-sets)                     | [Diagram Views](../views.md)       | State machines verify terminal exits, unreached states, and closed sets      | [VIEW-GROUNDED](../views.md#view-grounded-diagrams-include-only-passing-implemented-claims)                                                                                                                                                                                                                                         |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
