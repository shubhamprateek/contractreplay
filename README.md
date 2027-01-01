# ContractReplay

**A consumer-impact workbench for JSON APIs.** Compare recorded request/response fixtures against an existing and proposed OpenAPI 3.1 contract before shipping a change. See new fixture regressions grouped by consumer rather than only abstract schema diffs.

ContractReplay is a standalone Go server and responsive browser UI. It makes no API calls, requires no model, database, external service, account or key, and has no runtime dependencies outside the Go standard library. Uploads stay in process memory; the application does not persist or log their payloads. Use it locally for sensitive fixtures; redact data before using any externally hosted instance.

## Quick start

Requires Go 1.24 or later.

```sh
go run ./cmd/contractreplay
```

Open **http://127.0.0.1:8080**. Choose **Try a sample comparison**, then **Compare fixtures**. The example includes three new regressions, one existing failure, and two fixtures passing both contracts.

1. Upload or paste the old and new OpenAPI 3.1 JSON documents.
2. Supply a JSON array of consumer fixtures.
3. Compare, filter results by classification, and inspect the first mismatch on each supplied request or response. Download the report as JSON if desired.

The demo uses synthetic order fixtures and makes no real requests.

### CI / scripted HTTP use

With the server running:

```sh
curl --fail-with-body http://127.0.0.1:8080/api/compare \
  -H 'Content-Type: application/json' \
  --data-binary @cmd/contractreplay/web/demo.json
```

The endpoint returns HTTP 200 with counts, consumer summaries, and per-fixture baseline/candidate observations. A valid comparison with regressions is still HTTP 200: a CI caller should inspect `counts`, rather than treating the HTTP code as a compatibility verdict. Invalid envelopes return 400, oversized input 413, incorrect content type 415, and load shedding 503 with Retry-After.

## Fixture format

Use the **exact path template** as it appears under `paths`, not a resolved URL. Consumers and fixture names identify independent examples. Each pair of consumer/name must be unique.

```json
[
  {
    "consumer": "mobile-app",
    "name": "create order",
    "method": "POST",
    "path": "/orders",
    "request": {
      "body": {"sku": "DEMO-1", "quantity": 2}
    },
    "response": {
      "status": 201,
      "body": {"id": 42, "status": "created"}
    }
  }
]
```

- Provide `request`, `response` or both.
- `request: {}` means the request has no body; omitting `request` means request evidence is not supplied at all. `body: null` is explicit JSON null.
- `response: {"status": 200}` tests only the declared response status, not whether a real response lacks a body.
- Body fixtures use `application/json` semantics. The corresponding exact media type takes precedence over `application/*`, then `*/*`. Response definitions use exact status, then range (for example `2XX`), then `default`.
- A fixture may specify GET, POST, PUT, DELETE, PATCH, HEAD, OPTIONS or TRACE.

## Reading the report

| Classification | Baseline | Candidate |
| --- | --- | --- |
| New regression | Pass | Fail |
| Passing both | Pass | Pass |
| Fixed | Fail | Pass |
| Existing failure | Fail | Fail |
| Indeterminate | Unsupported | Any, or candidate unsupported |

Each observation includes individual request/response checks, a bounded JSON-pointer-style location rooted at `$` where applicable, and the first deterministic mismatch rather than an unbounded list. A definite failing check makes its observation fail, even if a second check is unsupported; otherwise an unsupported check makes the observation unsupported.

Regression means a **supplied fixture** that matched the old evaluated contract no longer matches the new evaluated contract. That is useful evidence for review, **not proof** that a real consumer will fail, or that all breaking changes have been detected. Validating an observed old response against a new API schema is not equivalent to validating every possible new response against a consumer's needs. A passing fixture says only that its supplied evidence passes the supported checks.

## Supported scope

This initial release is an intentionally strict, bounded subset of OpenAPI 3.1 (JSON) and JSON Schema 2020-12. It does not fully validate OpenAPI documents.

Supported schema keywords: boolean schemas, `type` (including type unions), `properties`, `required`, `dependentRequired`, `dependentSchemas`, `additionalProperties`, `items`, `prefixItems`, `contains`, `minContains`, `maxContains`, `enum`, `const`, `allOf`, `anyOf`, `oneOf`, `not`, `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minLength`, `maxLength`, `minItems`, `maxItems`, `minProperties`, `maxProperties`.

Tuple rules apply `prefixItems` to existing positional values and `items` to the remaining tail. A short tuple can pass unless `minItems` requires a longer one. `contains` counts elements matching its subschema, with optional lower/upper bounds; these bounds have no effect if `contains` is absent in the same schema object. The 32-subschema and validation-step limits still apply.

Conditional object dependencies follow JSON Schema 2020-12: a present
property (even null or false) activates its named dependency.
`dependentRequired` requires other property names to exist; `dependentSchemas`
applies the selected subschema to the entire object, not only the triggering
value. Both ignore non-object instances and allow empty dependency maps.
Each keyword accepts up to 32 triggers, with up to 256 distinct names per
required list; nested schemas and validation share the existing budgets.
Invalid, unsupported or over-limit dependencies produce an indeterminate
observation, even when a fixture omits the trigger. The older `dependencies`
keyword remains unsupported. No annotations from dependent schemas are
collected for unevaluated-property validation.

Acyclic direct references of the form `#/components/schemas/Name` are supported, including 3.1 sibling constraints. Path items, request bodies and responses may also reference their own local component bucket (`#/components/pathItems/Name`, `#/components/requestBodies/Name`, or `#/components/responses/Name`), including acyclic chains of up to 24 reference hops. Request/response Reference Objects may include string `summary` and `description` annotations; other siblings are unsupported. Path items with any reference siblings are unsupported because the merge semantics can be ambiguous. Resolution happens only for the selected path/method and supplied request/response evidence; the existing status and media-type precedence still applies. Missing, wrong-kind, malformed, cyclic, or over-limit references produce an unsupported observation.

External URLs, recursive schema references, non-component pointers (including `#/paths/…`), new resource identifiers, alternate dialects, and references on Operation Objects are not resolved. Other unsupported schema keywords (e.g. `pattern`, `unevaluatedItems`, `unevaluatedProperties`, `if`/`then`/`else`, `readOnly`/`writeOnly`) yield an explicit unknown observation if encountered in a relevant schema. Unknown extensions under `x-` and annotations (`format`, title, description, examples, default, externalDocs, deprecated, comment) do not assert validation: for example, `format: email` is not verified.

Out of scope: YAML, parameters and headers, path-template matching against concrete URLs, authentication/security, actual API execution, non-JSON body formats, runtime behavior, compatibility direction across all possible inputs/outputs and full OpenAPI document conformance.

See [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.html) and [JSON Schema 2020-12 validation](https://json-schema.org/draft/2020-12/json-schema-validation) for the complete standards.

## Architecture & reliability

```
Browser (embedded HTML, CSS, vanilla JS)
          | same-origin JSON
          v
Go HTTP boundary: MIME + size + 4-slot admission
          |
          v
Strict bounded JSON parser (duplicate keys rejected, decimal numbers exact)
          |
          v
Fixture operation resolver -> bounded schema compiler -> validator
          |
          v
Before / after observations -> classification -> consumer summaries
```

The transport is independent of the pure comparison package (`internal/replay`). Each request is isolated and stateless. Multiple Go replicas can provide HTTP capacity behind a reverse proxy; there is no shared state, storage synchronization or cross-replica failover requirement. Each process owns its own four-slot comparison gate and limits. Status checks and static assets do not use a comparison slot.

- 1 MiB combined input; 100 fixtures; JSON depth 48 and 30,000 value nodes; bounded keys, strings and numeric exponents.
- A schema compilation is bounded to 512 visits and depth 24; a validation is bounded to 10,000 steps. Local references are cached only within one compilation. Resource exhaustion never counts as a pass.
- Bounded response diagnostics, exact decimal arithmetic for numeric constraints and enum/const comparisons, deterministic sorting of object checks.
- Timeouts for headers, complete reads, writes and idle connections; concurrent overload rejection and graceful signal-driven shutdown.
- No uploads to third parties, outbound HTTP calls, telemetry, analytics, remote reference resolution, stored files or secrets. Same-origin browser requests, no CORS policy, no-store caching, output via text content, and strict Content Security Policy.
- Bind locally by default. `PORT=8080` allows deployment bind on all interfaces; `LISTEN_ADDR` overrides that (for example `127.0.0.1:8081`). Use HTTPS and access controls at your own trusted reverse proxy for a remote deployment. This app has no authentication and must not be exposed with sensitive inputs.

### Build and validate

```sh
go test -race ./...
go vet ./...
go build -o contractreplay ./cmd/contractreplay
node --check cmd/contractreplay/web/app.js
node --test cmd/contractreplay/web/app.test.cjs
```

The Go tests cover parser ambiguity and complexity limits, exact numeric behavior, schema constraints and unknowns, fixture classification and status precedence, HTTP endpoints, synthetic sample and overload/health behavior. The JS tests exercise DOM rendering, raw numeric preservation, filtering and file handling using a minimal synthetic DOM (not a substitute for device/browser testing).

## Contributions

See [CONTRIBUTING.md](CONTRIBUTING.md) for development and review guidance. Licensed under [MIT](LICENSE).
