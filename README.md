# PipelineLens

A small CI pipeline capacity workbench. Paste a directed acyclic graph of jobs, select a runner count (and optionally a second count for comparison), and inspect the critical path, finite-runner schedule, and lower bound.

## Run locally

Go 1.25+:

```sh
go run .
```

Open http://localhost:8080. Set `PORT` to use another port. No database, credentials or model API is required. The server is stateless, does not retain submitted data, and makes no outbound requests.

## API

`POST /api/analyze` accepts a single JSON object:

```json
{"runnerLimit":2,"jobs":[{"id":"build","durationMs":2000,"dependsOn":[]},{"id":"test","durationMs":3000,"dependsOn":["build"]}]}
```

Optional `comparisonRunnerLimit` (1–100, or omitted/null) evaluates a second capacity on the same validated graph, returning a `comparison` object with its runner count, lower bound, finish and slots. `finishDeltaMs` is candidate minus baseline: negative is faster, positive slower. The utilization values are fractions of configured runner capacity used, including completely idle runners; they are not billed minutes. When omitted, the original response is unchanged. Both scenarios share the same job durations and dependency graph, and neither is guaranteed optimal. A larger runner count is not guaranteed to improve a heuristic schedule.

Durations are integer milliseconds (1–86,400,000); 1–500 jobs; 1–100 runners; 512 KiB request limit; at most eight active analyses (excess requests receive 503 and Retry-After). Job names are unique ASCII identifiers. Unknown dependencies, duplicate edges, cycles and invalid values are rejected. `GET /healthz` is a lightweight health probe.

## Scheduling

The graph is topologically sorted; a reverse pass computes the longest remaining dependency path. With unlimited runners its maximum is the critical-path duration. A finite-runner list scheduler prioritizes ready jobs with the longest remaining path, then lexicographic ID; simultaneous completions are processed together. The lower bound is max(critical path, ceil(total work / runner count)). The generated schedule is feasible under these assumptions, not guaranteed optimal. Identical runners, no transfer/startup cost, and known deterministic job durations are simplifications, not live GitHub Actions metrics.

The HTTP layer is separate from the pure graph/scheduling package and serves a bundled responsive UI. There are no external runtime dependencies. Tests include validation, schedule feasibility, determinism, and HTTP contract checks.

## Test

```sh
go test -race ./...
go vet ./...
node --test web/app.test.cjs
go build .
```

Deploy as a standalone Go service or build the provided OCI image. GitHub Pages alone cannot run the Go API. No paid hosting is required for local use.
