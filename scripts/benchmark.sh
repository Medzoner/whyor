#!/usr/bin/env bash
# Compares code generation time and peak memory of whyor, google/wire and
# goforj/wire on the same generated application. Requires GNU time.
# Usage: scripts/benchmark.sh [local packages] [runs]
set -euo pipefail
export LC_ALL=C

packages=${1:-100}
runs=${2:-5}
google=v0.7.0
goforj=v1.4.0
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT
export GOWORK=off GOFLAGS=-mod=mod XDG_CACHE_HOME="$work/cache"
export GOCACHE=${GOCACHE:-$(go env GOCACHE)}

mkdir -p "$work/bin"
go -C "$root" build -o "$work/bin/whyor" ./cmd/whyor
GOBIN="$work/bin" go install "github.com/google/wire/cmd/wire@$google"
mv "$work/bin/wire" "$work/bin/google-wire"
GOBIN="$work/bin" go install "github.com/goforj/wire/cmd/wire@$goforj"
mv "$work/bin/wire" "$work/bin/goforj-wire"

# application DIR: one provider per package, each depending on the previous one.
application() {
  mkdir -p "$1/app"
  printf 'module example.com/bench\n\ngo 1.26.0\n' >"$1/go.mod"
  local imports="" providers="" previous="" i
  for i in $(seq 1 "$packages"); do
    mkdir -p "$1/p$i"
    {
      printf 'package p%s\n\nimport (\n\t"net/http"\n\n\t"google.golang.org/grpc"\n' "$i"
      [ -z "$previous" ] || printf '\t"example.com/bench/%s"\n' "$previous"
      printf ')\n\ntype T struct {\n\tClient *http.Client\n\tServer *grpc.Server\n}\n\n'
      printf 'func New(%s) *T { return &T{} }\n' "${previous:+*$previous.T}"
    } >"$1/p$i/p.go"
    imports+="	\"example.com/bench/p$i\""$'\n'
    providers+="p$i.New, "
    previous=p$i
  done
  printf 'package app\n' >"$1/app/app.go"
  printf '//go:build wireinject\n\npackage app\n\nimport (\n\t"github.com/google/wire"\n\n%s)\n\nfunc Init() *%s.T { panic(wire.Build(%s)) }\n' \
    "$imports" "$previous" "${providers%, }" >"$1/app/wire.go"
}

for tool in google-wire goforj-wire whyor; do
  application "$work/$tool"
done
"$work/bin/whyor" migrate -w "$work/whyor" >/dev/null 2>&1
for tool in google-wire goforj-wire whyor; do
  cd "$work/$tool"
  [ "$tool" != whyor ] || go mod edit -require=github.com/Medzoner/whyor@v0.0.0 -replace="github.com/Medzoner/whyor=$root"
  go get google.golang.org/grpc@v1.81.0 >/dev/null 2>&1
  go mod tidy >/dev/null 2>&1
  go build ./...
done

# measure TOOL SCENARIO: median wall time and highest peak memory.
measure() {
  cd "$work/$1"
  local i
  : >"$work/samples"
  for i in $(seq 1 "$runs"); do
    case $2 in
      body) printf '\nfunc body%s() int { return %s }\n' "$i" "$i" >>p1/p.go ;;
      signature) printf '\nfunc Exported%s() int { return %s }\n' "$i" "$i" >>p1/p.go ;;
    esac
    /usr/bin/time -a -o "$work/samples" -f '%e %M' "$work/bin/$1" gen ./app >/dev/null 2>"$work/log" ||
      { cat "$work/log" >&2; exit 1; }
  done
  sort -n "$work/samples" | awk -v tool="$1" -v scenario="$2" '
    { t[NR] = $1; if ($2 > m) m = $2 }
    END { printf "| %s | %s | %.2f s | %d MB |\n", scenario, tool, t[int((NR + 1) / 2)], m / 1024 }'
}

go version
printf '%s local packages, median of %s runs\n\n' "$packages" "$runs"
printf '| Change | Tool | Time | Peak memory |\n|---|---|---:|---:|\n'
for tool in google-wire goforj-wire whyor; do
  (cd "$work/$tool" && "$work/bin/$tool" gen ./app >/dev/null 2>&1)
done
for scenario in unchanged body signature; do
  for tool in google-wire goforj-wire whyor; do
    measure "$tool" "$scenario"
  done
done
