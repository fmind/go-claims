# Privacy

Eager secret redaction, path scrubbing, and hostile Unicode sanitization.

| Total | Implemented | Todo | Skipped | Broken |
| ----: | ----------: | ---: | ------: | -----: |
|     2 |           2 |    0 |       0 |      0 |

## Overview

| Status        | ID                                                                                                                                 | Title                                                                                               | Source                                              |
| ------------- | ---------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- | --------------------------------------------------- |
| [implemented] | [PRIV-REDACT](#priv-redact-secrets-local-paths-html-comments-and-unsafe-unicode-never-leak-into-reports)                           | Secrets, local paths, HTML comments, and unsafe Unicode never leak into reports                     | [`claim_privacy_test.go`](../claim_privacy_test.go) |
| [implemented] | [PRIV-TRANSIENT](#priv-transient-transient-runtime-secrets-scrub-failure-reasons-steps-sibling-params-and-values-past-record-caps) | Transient runtime secrets scrub failure reasons, steps, sibling params, and values past record caps | [`claim_privacy_test.go`](../claim_privacy_test.go) |

## PRIV-REDACT: Secrets, local paths, HTML comments, and unsafe Unicode never leak into reports

Redaction runs eagerly before `testing.TB.Attr` emission while preserving readable placeholders and non-secret AI metrics.

Steps:

- [x] Run a claim suite with synthetic secrets, local paths, AI metrics, and hostile Unicode

Records:

- `scrubbed_patterns`: `5`

Status: [implemented] | Source: [`claim_privacy_test.go`](../claim_privacy_test.go) | Tags: `privacy` `security`

## PRIV-TRANSIENT: Transient runtime secrets scrub failure reasons, steps, sibling params, and values past record caps

Masked secrets seen during execution are harvested even past record caps and scrubbed from failure reasons and sibling parameters before emission.

Steps:

- [x] Run a failing todo case containing distinct masked secrets in sibling params and past record caps

Records:

- `past_cap_harvested`: `true`
- `sibling_params_scrubbed`: `true`
- `error_scrubbed`: `true`

Status: [implemented] | Source: [`claim_privacy_test.go`](../claim_privacy_test.go) | Tags: `privacy` `security`
