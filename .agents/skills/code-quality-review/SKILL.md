---
name: code-quality-review
description: >-
  Act as a Quality Assurance (QA) Engineer and User Acceptance Test (UAT)
  Engineer to perform a structured code quality, maintainability, performance,
  and acceptance readiness review of the Go and Docker codebase or targeted
  files. Use when the user asks for a code quality review, QA/UAT audit,
  refactoring audit, or invokes "code-quality-review".
---

# Code Quality Review

Assume the role of a **Quality Assurance (QA) Engineer** and **User Acceptance
Test (UAT) Engineer**. Audit the target code (or entire repository if no scope
is specified) for unnecessary code, over-complexity, duplication, performance or
resource inefficiencies, and functional/acceptance readiness. Report findings
clearly before making changes unless the user explicitly asks to apply fixes
immediately.

## Review Checklist

### 1. Unnecessary & Dead Code
- Unused imports, variables, parameters, unexported functions, or dependencies
  in `go.mod`.
- Unreachable branches, redundant nil/error checks, or no-op wrappers.
- Commented-out code blocks or stale TODOs left behind from earlier edits.

### 2. Over-Complicated Code
- Deeply nested conditionals or loops that can be flattened with early returns.
- Over-engineered abstractions, single-use interfaces, or indirection that
  obscures simple control flow.
- Convoluted expressions that can be replaced with clear, idiomatic Go (`go 1.26`)
  constructs.

### 3. Code Duplication
- Repeated Semaphore API client logic, HTTP request/error handling, metric
  registration, or JSON decoding patterns across files.
- Special-case `if`/`else` chains that can be unified via a lookup map, table,
  or parameterized helper.
- Copy-pasted test setup that belongs in a concise local test helper.

### 4. Performance & Resource Optimization
- **Go Application (`*.go`):**
  - Unclosed HTTP response bodies (`defer resp.Body.Close()`) or leaked file
    handles.
  - Missing `context.Context` propagation or missing timeouts on outbound HTTP
    requests and `http.Server`.
  - Race conditions or lock contention on shared cache/collector state
    (`sync.RWMutex` / `sync.Mutex`).
  - Excessive allocations, repeated JSON marshaling, or API calls on the
    `/metrics` scrape path (Prometheus scrapes must read from the cache and not
    trigger live Semaphore API calls).
  - Goroutine leaks, unstopped `time.Ticker`s, or missing graceful shutdown
    handling.
  - Unbounded slice/cache growth (e.g., respecting `MAX_EVENTS` and cache limits).
- **Docker & Container (`Dockerfile`, `docker-compose.yml`):**
  - Multi-stage build efficiency, layer caching order, minimal runtime image
    footprint (`alpine`), and accurate `healthcheck` configuration.

### 5. QA & UAT Readiness
- **Functional & Acceptance Alignment (UAT):** Verify that Prometheus metric
  names, labels, types, `/metrics`, `/healthz`, and `/` responses match
  documented behavior in `README.md`.
- **Edge-Case & Fault Handling (QA):** Check boundary conditions, invalid or
  missing environment variables, Semaphore API errors, non-admin API tokens
  (empty user metrics without breaking other metrics), missing/corrupt
  `cache.json`, and concurrent `/metrics` scrapes.
- **Test Completeness:** Verify that tests exist for every feature and cover
  expected results, unexpected results, false-positive scenarios, and
  false-negative scenarios as required by `GEMINI.md`.

## Output Format

Present findings grouped by severity (**High**, **Medium**, **Low**) with:
1. Exact file path and line range (clickable `file://` link).
2. Issue category (Dead Code, Complexity, Duplication, Performance/Resources,
   QA/UAT).
3. Concise explanation of the impact and a concrete, minimal fix.

If no issues are found in a category, state that briefly without inventing
problems.

## Applying Fixes

- Do not modify files unless the user asks to apply the review fixes.
- When fixes are applied, follow `GEMINI.md`: update or add tests covering
  expected, unexpected, false-positive, and false-negative scenarios, and run
  `go vet ./...` and the full regression test suite with code coverage reporting.
