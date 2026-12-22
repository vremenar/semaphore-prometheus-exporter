# Project Rules (Semaphore Prometheus Exporter)

The following rules are mandatory whenever working on this project:

## Language
- **All project work must be in English** (code, comments, docstrings, UI text, documentation, tests, skills, etc.), regardless of whether the user writes prompts in Croatian.

## Documentation
- **Update or write a README for every developed feature** (in the root `README.md` or a dedicated feature README linked from it), documenting its purpose, configuration (environment variables), Prometheus metrics / HTTP endpoints, and how to run/test it.

## Git & Branch Management
- **Never open new branches** — branch management is handled exclusively by the user.
- **Never run `git add`, `git commit`, `git push`, `git merge`, `git rebase`, `git checkout -b`, or similar mutating git commands** — all git operations are handled exclusively by the user (only read-only checks such as `git status` or `git diff` are permitted when needed).

## Testing & Code Coverage
- **Write Go tests (`*_test.go`) for every feature**.
- Every test suite must cover:
  - **Expected results** (happy path / valid inputs)
  - **Unexpected results** (edge cases, invalid inputs, error handling)
  - **False-positive scenarios** (ensure invalid/unaccepted cases do not mistakenly pass as valid)
  - **False-negative scenarios** (ensure valid/accepted cases are not mistakenly rejected)
- **After every change** (code, configuration, dependencies, or container files), run static analysis and the **full regression test suite** (`go vet ./...` and `go test -v -cover ./...`, or `go test -v -race -coverprofile=coverage.out -covermode=atomic ./...` when CGO/race detector is available) and always report in your response:
  - detailed test results (passed / failed / skipped counts)
  - **code coverage percentage**
  - (if `go` is not installed/available in the current environment, explicitly report that tests could not be run locally).

## Build & Container Verification
- **After every code change** (once tests pass), verify that the Go binary builds cleanly (`go build ./...`) and that any changes remain compatible with `Dockerfile`, `docker-compose.yml`, and the CI/CD pipeline (`.github/workflows/docker-image-ci.yml`).
- **Never commit or document internal IP addresses, hostnames, SSH targets, tokens, or credentials** in repository files.
