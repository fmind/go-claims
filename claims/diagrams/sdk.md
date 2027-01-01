# SDK

See [Claims](../README.md) and [CONTEXT.md](../CONTEXT.md).

## Entities

```mermaid
erDiagram
  accTitle: SDK entities
  accDescr: Verified domain entities, proven keys, and relationships grounded in passing claims.
  Case {
    string Name
    map Params
    string Status
    string[] Tags
  }
  Module {
    string Slug
    string Title
    string Description
  }
  Spec {
    string ID PK
    string Title
    string Status
    string[] Tags
  }
```

| Entity   | Description                                         | Verified Constraints                                                    | Proven by                                                                                                                                        |
| -------- | --------------------------------------------------- | ----------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `Case`   | Parameterized sub-case metadata inside a claim.     | reject `Params`: unsupported non-JSON struct params                     | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) ([`claim_views_test.go`](../../claim_views_test.go)) |
| `Module` | Shared report-level metadata for a suite of claims. | reject `Slug`: reserved module slugs like readme or index               | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) ([`claim_views_test.go`](../../claim_views_test.go)) |
| `Spec`   | Behavioral claim specification metadata.            | reject `Title`: blank claim title; reject [PK] `ID`: duplicate claim ID | [VIEW-SDK](../views.md#view-sdk-authoring-structs-enforce-slug-id-and-parameter-invariants) ([`claim_views_test.go`](../../claim_views_test.go)) |
