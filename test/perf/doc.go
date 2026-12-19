// Package perf holds end-to-end performance benchmarks for the hanko CLI.
// BenchmarkVersionColdStart times whole `hanko version` processes (spawn included) on a synthetic ~10k-commit repo, the ROADMAP M7 latency target.
//
// Like test/smoke, the test binary re-execs itself as hanko unless HANKO=/path/to/hanko points at a real build.
// Benchmarks only run with -bench, so `go test ./...` and `nix flake check` skip them; run `just bench`.
// There is deliberately no latency assertion: shared CI runners are too noisy for one.
package perf
