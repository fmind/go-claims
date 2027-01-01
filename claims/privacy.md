# Privacy

Eager secret redaction, automatic panic and log secret harvesting, path scrubbing, and hostile Unicode sanitization.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     2 |           2 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                  | Title                                                               | Source                                                                                                     |
| ------------- | --------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| [implemented] | [PRIV-REDACT](#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)            | Secrets, host paths, comments, and unsafe Unicode stay scrubbed     | [`claim_privacy_test.go`](../claim_privacy_test.go) (`TestPrivRedactSecretsPathsAndUnicode`)               |
| [implemented] | [PRIV-TRANSIENT](#priv-transient-transient-secrets-scrub-failure-reasons-sibling-params-and-panics) | Transient secrets scrub failure reasons, sibling params, and panics | [`claim_privacy_test.go`](../claim_privacy_test.go) (`TestPrivTransientSecretsScrubErrorsParamsAndPanics`) |

## Dependencies

```mermaid
flowchart LR
  accTitle: Privacy Dependencies
  accDescr: Local claim dependencies and direct external prerequisites.
  PRIV_REDACT["PRIV-REDACT"]
  PRIV_TRANSIENT["PRIV-TRANSIENT"]
  PRIV_TRANSIENT --> PRIV_REDACT
```

## PRIV-REDACT: Secrets, host paths, comments, and unsafe Unicode stay scrubbed

Redaction runs eagerly before `testing.TB.Attr` emission while preserving readable placeholders, safe identifier names, and non-secret AI token metrics.

Steps:

- [x] Scrub secrets, host paths, ANSI/bidi Unicode, and HTML comments before `testing.TB.Attr` emission
- [x] Mask sensitive keys (`api_key`, `auth_header`, `claims.Mask`) while preserving safe identifiers and AI token counters

Metadata:

- Status: [implemented]
- Source: [`claim_privacy_test.go`](../claim_privacy_test.go) (`TestPrivRedactSecretsPathsAndUnicode`)
- Tags: `privacy` `security`

## PRIV-TRANSIENT: Transient secrets scrub failure reasons, sibling params, and panics

Masked secrets and structured credential errors (including unexported fields) are harvested eagerly across truncated records, `c.Fatalf`/`c.Logf`, and recovered panics before emission.

Steps:

- [x] Scrub masked and truncated-record secrets from raw `testing.TB.Attr` streams, sibling params, and failure reasons
- [x] Harvest structured credential secrets automatically from unredacted `panic` values

Metadata:

- Status: [implemented]
- Source: [`claim_privacy_test.go`](../claim_privacy_test.go) (`TestPrivTransientSecretsScrubErrorsParamsAndPanics`)
- Requires: [PRIV-REDACT](#priv-redact-secrets-host-paths-comments-and-unsafe-unicode-stay-scrubbed)
- Tags: `privacy` `security`
