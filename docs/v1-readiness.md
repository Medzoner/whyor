# v1 readiness: proposed compatibility contract and release gates

Status: **proposal, not a v1 release declaration**. Current releases remain 0.x.
This checklist complements the [verified contracts](guarantees.md). A configured
CI job is not evidence that the corresponding platform has passed.

## Proposed v1 compatibility boundary

| Surface | Proposed 1.x commitment |
|---|---|
| Public Go declaration API | Preserve exported signatures and documented semantics for supported declarations. |
| CLI | Preserve documented commands, option forms and success/failure behavior. Invalid arguments may be rejected more precisely. |
| Generated source | Preserve documented initialization, provider reuse and cleanup semantics. Local names, formatting and byte-for-byte output across releases are not API. |
| JSON graphs | Keep version 1 field meanings and types compatible. Consumers should tolerate additive fields. Incompatible schema changes require explicit versioning. |
| Human diagnostics and text/DOT/Mermaid graphs | Informational output, not a stable machine-parsing interface. |
| Internal packages | No public compatibility commitment. |

The CLI normally exits 0 on success and 1 for command failures, stale output or
unused providers. It exits 2 if reporting a command error to stderr also fails.
Operating-system termination, including signal handling outside the managed
watch loop, is not covered by those normal exit-code guarantees.

## Bounded support, not support for every Go program

- Proposed initial toolchain baseline: the Go version declared in `go.mod`.
  CI tests Go 1.26 and 1.27 on Linux, matching the releases supported by the Go
  team. The policy for future minimum-version changes still needs approval.
- Native CI is configured for Linux, macOS and Windows. macOS and
  Windows run the latest Go only.
- The Windows symlink rejection test currently skips because creation needs
  extra privileges. Do not describe Windows symlink behavior as tested by it.
- The loader uses `-tags=whyor` and the current build environment. The CLI does
  not expose `-tags`, `GOOS` or `GOARCH` flags. Inherited Go environment settings
  and custom tag interactions still need a deliberate support policy.
- A single package output is named `whyor_gen.go`. Safe handling of multiple
  platform-specific injector variants remains an open gate, not an implied
  supported feature.

## Obsolete outputs: proposed explicit/manual policy

Do not automatically delete files when an injector disappears. Users remove
obsolete generated files explicitly and run compilation and tests together
with `whyor check`, which reports owned orphan outputs in matching packages.
A passing freshness check does not cover packages excluded by the chosen
patterns or build constraints. Automatic deletion is not required for v1
provided this limitation remains documented and covered by regression tests.

## Evidence and remaining gates

| Gate | Evidence / current state | Required before RC |
|---|---|---|
| CLI argument validation | `cmd/whyor/args_test.go` covers accepted grammar, invalid options, empty arguments and no directory creation on invalid init. | Keep documented grammar and tests aligned. |
| Repeatable generation | `internal/gen/reproducibility_test.go` compares all examples across repeated generation and fresh package loads. | Extend to separate processes and package ordering; do not infer a universal guarantee from examples alone. |
| Native platforms | `.github/workflows/ci.yml` now runs vet, tests, freshness and unused checks on three OS runners; Linux also runs race tests. | Obtain green remote runs and inspect platform-specific skips. |
| Imported sets and tagged helpers | Generic imported providers have existing tests. That is not complete source-reference validation. | Test imported sets, aliases, unexported references and helpers available only under tags. |
| Build variants | Existing tests reject untagged injectors. | Decide and test custom tags and platform-specific declarations. |
| Identifier shadowing | Parameter-shadowing regression exists. | Audit package-level names and other source expressions. |
| Orphan outputs | `TestRemovingInjectorReportsButDoesNotDeleteOrphanOutput` verifies check reports the orphan and neither mode changes it. | Approve the documented manual-removal policy. |
| Compatibility | Proposed boundary above. | Approve API, JSON, CLI and minimum-Go policies. |
| Real consumer | `medzoner-go` was previously observed on whyor v0.7.1. | Recheck its current dependency, migrate on a separate branch, regenerate and run its tests before RC approval. |

## Release sequence

1. Close the gates with tests or an explicit, documented unsupported scope.
2. Review the diff and verify native CI, full tests, race tests and generated
   example freshness.
3. Validate a real-consumer migration without silently changing its deployment.
4. With explicit approval, publish `v1.0.0-rc.1` and collect migration feedback.
5. Publish `v1.0.0` only after the agreed compatibility policy and release gates
   are satisfied. No date or number of 0.x releases substitutes for evidence.
