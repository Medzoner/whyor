# whyor reference

Declarations, lifecycle, command line and limitations. Start with the
[README](../README.md) for a first injector.

## API at a glance

| Declaration | Purpose |
|---|---|
| `Build(...)` | Declare an injector with `panic(whyor.Build(...))`. |
| `Set(...)` | Group providers and options into a reusable set. |
| `Bind[I, T]()` | Supply interface `I` using a provider for concrete type `T`. |
| `Value[T](v)` | Supply an expression as a dependency of type `T`. |
| `Struct[T](fields...)` | Construct `T` and/or `*T` from field dependencies. |
| `FieldsOf[T]("A", "B")` | Expose named fields of a provided struct or pointer. |
| `Many[T](providers...)` | Construct a `[]T` from multiple providers. |
| `AutoBind[T]()` | Select `T` for requested interfaces it implements, when unambiguous. |
| `Closer[T]()` | Register `T.Close()` as cleanup for a provider without its own cleanup. |
| `Cleanup` | A `func(context.Context) error` type for explicit, error-aware shutdown. |

### Collect implementations into a slice

```go
whyor.Many[Handler](NewUsersHandler, NewOrdersHandler)
// Provides []Handler in declaration order.
```

`Many` elements are not automatically registered as standalone dependencies.
If another constructor needs `*UsersHandler`, register its provider outside
`Many` too. A shared function provider is called once per injector.

### Bind interfaces automatically

```go
whyor.Set(NewPostgres, whyor.AutoBind[*Postgres]())
```

The concrete type still needs a provider. Automatic binding succeeds only
when exactly one registered `AutoBind` type implements the requested interface.
Use explicit `Bind` declarations when you want to control the choice.

### Instantiate generic providers

Generic constructors are supported when every type argument is explicit:

```go
var Repositories = whyor.Set(
	NewRepository[User],
	NewRepository[Order],
	NewPair[User, Order],
)
```

The generator emits calls such as `NewRepository[User](...)`. Go checks the
constraints; whyor resolves the instantiated constructor's dependencies.
No type argument inference or automatic search for generic instantiations is performed.

Each function instantiation is called once per injector. Different type
arguments stay distinct, even when they produce the same result type. Use
`Many` to collect such results; otherwise the usual duplicate-provider rule
applies. Alias-equivalent arguments identify the same instantiation.

### Construct structs and expose configuration fields

```go
whyor.Struct[Dependencies]()              // exported fields, except whyor:"-"
whyor.Struct[Dependencies]("Store", "Log") // only the named fields
whyor.FieldsOf[*Config]("Addr", "Port")   // provides the field types
```

`Struct[T]()` and `Struct[T]("*")` use the same default field selection.
If both `T` and `*T` are requested, they are constructed independently.
Fields exposed by `FieldsOf` must have distinct types, or they collide as providers.

Types are matched using Go's identity rules, including aliases nested in
signatures, structs and generic type arguments. Distinct defined types are
not merged, even if their underlying types match.

## Errors and cleanup

Providers and injectors support these result shapes:

```go
T
(T, error)
(T, func())
(T, func(), error)
(T, whyor.Cleanup)
(T, whyor.Cleanup, error)
```

If a reachable provider returns an error or cleanup, the injector must expose
the corresponding result too. Cleanups run in **reverse acquisition order**:
on success the caller receives a combined cleanup; on a provider error,
previously acquired resources are released before returning.

```go
// Inside a function that returns an error:
app, cleanup, err := InitApp("production")
if err != nil {
	return err
}
defer cleanup()
_ = app // Use the initialized application.
```

See [examples/basic](../examples/basic) for a complete cleanup-enabled injector.
On error, each provider must release resources it acquired internally; the
injector only calls cleanups returned by previously successful providers.

For types that already have `Close()` or `Close() error`, add
`whyor.Closer[*DB]()`. A provider's explicit cleanup takes precedence. With
a legacy `func()` injector, errors returned by `Close()` are discarded; with
`whyor.Cleanup`, they are aggregated. Cleanup functions should be non-nil on
successful construction.

### Shutdown with context and errors

```go
func InitApp(ctx context.Context) (*App, whyor.Cleanup, error) {
	panic(whyor.Build(Providers, NewApp))
}
```

After successful initialization, call the returned cleanup with your shutdown
context, for example inside a function returning an error:

```go
app, cleanup, err := InitApp(ctx)
if err != nil {
	return err
}
_ = app // Run the application before initiating shutdown.
stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
return cleanup(stopCtx)
```

- Providers may return `whyor.Cleanup`, another named function type with the same
  underlying signature, or plain `func(context.Context) error`.
- The injector must expose a context-aware cleanup if any reachable provider
  requires one. Legacy `func()` providers can be combined with it unchanged.
- Every acquired cleanup is called in reverse order, even after a cleanup error.
  Errors are combined with `errors.Join`, preserving `errors.Is` / `errors.As`.
- On successful initialization, your shutdown context is forwarded unchanged.
- On failed initialization, cleanup errors are joined with the initialization
  error. Rollback uses `context.WithoutCancel` on an injector context parameter,
  preserving values but removing cancellation and deadlines. If there is no such
  parameter, it uses `context.Background()`.
- **Rollback has no generated deadline.** Cleanup implementations must bound
  blocking operations themselves. Shutdown deadlines are cooperative: the
  generator does not spawn goroutines or forcibly stop cleanup calls.
- Cleanups are not made idempotent or concurrency-safe; the caller should invoke
  the combined cleanup once.

See [examples/lifecycle](../examples/lifecycle) for mixed legacy/modern cleanup,
`Close()` error aggregation and rollback tests.

## CLI

Package patterns default to `./...`.

| Command | Use |
|---|---|
| `whyor gen ./...` | Write changed `whyor_gen.go` files. |
| `whyor gen -w ./...` | Generate initially, then watch Go files under the current directory. |
| `whyor check ./...` | Exit nonzero if generated code is stale, owned output is orphaned, or generation fails. |
| `whyor unused ./...` | List function providers declared in injectors but never called by any analyzed injector; exit nonzero if found. |
| `whyor show ./...` | Display dependency trees. |
| `whyor show -f mermaid ./...` | Export Mermaid graphs. |
| `whyor show -f dot ./...` | Export Graphviz graphs. |
| `whyor show -f json ./...` | Export a versioned document containing all matching injectors. |
| `whyor init ./internal/app` | Create a declaration skeleton without overwriting `wire.go`. |
| `whyor migrate .` | List the changes converting Wire declarations, and constructs to handle first. |
| `whyor migrate -w .` | Apply that conversion. See the [migration guide](migrating-from-wire.md). |

Options must precede package patterns: `gen -w`, `migrate -w` and
`show -f FORMAT` are the supported option forms. Unknown, repeated or misplaced options and empty
arguments are rejected before loading packages or writing files. `init` and
`migrate` accept at most one directory. To name a directory beginning with `-`, use `./-name`.
Go tool flags such as `-tags` are not forwarded by the CLI.

### Understand your dependency graph

```text
InitApp
└── *App [NewApp]
    └── Store [Bind]
        └── *PG [NewPG]
            └── *Config [NewConfig]
                └── string [parameter dsn]
```

Repeated dependencies are marked `(*)` in the tree. Graph output is useful for
code reviews and architecture documentation. With Graphviz installed:

```sh
whyor show -f dot ./internal/app | dot -Tsvg > dependencies.svg
```

### Integrate with your tools

```sh
whyor show -f json ./... > dependencies.json
```

The JSON document contains `version: 1` and a `graphs` array. Each graph has
its package, injector, source position, root node ID, nodes and edges. Nodes
identify their type and provider (or injector parameter); source positions
are included where available. Edges point **from a consumer to its dependency**.
Node IDs are local to each injector, not persistent identifiers across code changes.
Positions use the paths reported by the Go loader, which can be absolute.

An invalid injector returns an error rather than partial JSON. No matching
injectors produces an empty `graphs` array.

### Follow a failed resolution

Errors include the path from the injector's result to the dependency that
cannot be built, including provider and binding locations:

```text
wire.go:20:8: Init: no provider for *DB (needed by *Postgres)
    dependency path:
      *Server [NewServer] at providers.go:10:6
      → *App [NewApp] at providers.go:9:6
      → Store [Bind] at wire.go:20:50
      → *Postgres [NewPostgres] at providers.go:8:6
      → *DB
```

Ambiguous automatic bindings name the candidate types and suggest an explicit
`Bind`, rather than reporting a misleading missing provider. Duplicate
providers report both source positions.

### Pin the generator in your module

```sh
go get -tool github.com/Medzoner/whyor/cmd/whyor
go tool whyor gen ./...
```

`go.mod` then records the generator version for every contributor and CI job.

### Automate generation

Place the directive in a file **without** the `whyor` tag:

```go
//go:generate whyor gen .
```

```sh
go generate ./...
```

For CI, after installing the generator:

```sh
go test ./...
whyor check ./...
whyor unused ./...
```

`check` verifies freshness; it does not replace compilation and tests.

## Current limitations

See [generation contracts and v1.0 readiness](guarantees.md) for verified
guarantees, output-file ownership and remaining stabilization work.

- Providers must be plain functions. Generic providers require all type arguments to be supplied explicitly; methods are unsupported.
- The last parameter of a variadic provider `f(opts ...T)` is a dependency on `[]T`.
- Injectors must be non-generic functions.
- Injectors must contain the declaration `panic(whyor.Build(...))` as their only statement.
- Injector parameters must not shadow predeclared Go identifiers such as `error`, `nil` or `new`.
- Generated code calls providers; it does not copy helpers from tagged files.
- `Many` does not accept nested `Many`, `Bind`, `AutoBind` or `Closer` declarations.
- Dependency resolution is type-based: multiple providers of the same type conflict outside `Many`.
- Watch mode polls every 500 ms under the current directory and excludes generated Go files, `vendor`, `testdata` and hidden directories.
- Graph exports and diagnostics are evolving alongside the pre-1.0 API.

