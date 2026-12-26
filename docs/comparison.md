# Choosing a dependency injection approach

Checked in December 2026 against google/wire v0.7.0, goforj/wire v1.4.0 and
whyor `main`. Please [report](https://github.com/Medzoner/whyor/issues) anything
outdated or unfair.

## When not to use whyor

- **Your application has a handful of constructors.** Write the calls by hand.
- **You have Wire code and want no change.** Use [goforj/wire](https://github.com/goforj/wire).
  It is a maintained fork that accepts existing Wire declarations.
- **You need a stable API today.** whyor is pre-1.0.
- **You want modules started and stopped by a framework.** Look at
  [Fx](https://github.com/uber-go/fx).

## Compile-time generators

| | google/wire | goforj/wire | whyor |
|---|---|---|---|
| Status | Archived | Maintained, 1.x | Maintained, pre-1.0 |
| Existing Wire declarations | Yes | Yes | Converted by `whyor migrate` |
| Generic providers, `NewRepo[User]` | No | No | Yes |
| Several providers into `[]T` | No | No | `Many` |
| Automatic interface binding | No | No | `AutoBind`, if unambiguous |
| Cleanup with context and error | No, `func()` only | No, `func()` only | `Cleanup` |
| `Close()` as cleanup | No | No | `Closer` |
| Graph export | No | No | Tree, Mermaid, DOT, JSON |
| Unused providers | Error in `gen` | Error in `gen` | Separate `whyor unused` |
| Helpers in tagged files | Copied | Copied | Must be in untagged files |
| Watch mode | No | Yes, filesystem events | Yes, polling |
| Persistent generation cache | No | Yes | No |

## Runtime containers

Fx and [dig](https://github.com/uber-go/dig) resolve constructors with
reflection when the application starts. They need no generation step, and Fx
manages application lifecycle. In return, a missing dependency is found when
the graph is built at run time, not at generation time.

## Generation time

100 local packages, each importing `net/http` and gRPC. Median of 7 runs and
highest peak memory, Go 1.26.0 on linux/amd64, build cache warm:

| Change | google/wire | goforj/wire | whyor |
|---|---:|---:|---:|
| None | 1.10 s, 535 MB | **0.01 s, 35 MB** | 0.21 s, 56 MB |
| Function body | 1.03 s, 550 MB | **0.10 s, 39 MB** | 0.51 s, 90 MB |
| New exported function | 1.04 s, 533 MB | **0.10 s, 39 MB** | 0.53 s, 90 MB |

goforj/wire is the fastest here, thanks to its cache. whyor keeps no cache of
its own: it reads the export data of the Go build cache, so there is nothing
extra to invalidate. With a cold build cache, the first run compiles
dependencies and is much slower; the following `go build` reuses that work.

Results depend on the dependency graph and the machine. In this chain of
packages, whyor's advantage over google/wire disappears after an edit at 400
packages. Measure yours:

```sh
bash scripts/benchmark.sh 100 7
```
