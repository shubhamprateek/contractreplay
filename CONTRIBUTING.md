# Contributing

ContractReplay welcomes bug reports, evaluator improvements, accessibility fixes and test cases.

- Use a fork and a focused pull request; explain the consumer problem and include a small synthetic fixture that reproduces it.
- Keep the offline/no-secret/no-external-reference boundary intact. Never submit proprietary contracts, credentials, production payloads or identifying customer data.
- New schema semantics must have positive, negative, composition and unsupported-case tests. Unsupported or resource-limited behavior must be explicit, not silently passing.
- Run `gofmt`, `go test -race ./...`, `go vet ./...`, `go build ./cmd/contractreplay`, and the JavaScript checks described in the README. For UI changes, verify keyboard operability and narrow layouts when feasible.
- Describe accurately what was and wasn't tested. Do not claim full standards conformance, live API compatibility, or production resiliency that was not measured.
- Keep the project readable, dependency-light, and conservative about false-positive passes.

Report security concerns privately to the repository owner instead of including exploit details or real secrets in a public issue.
