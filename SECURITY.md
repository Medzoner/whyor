# Security policy

## Supported versions

Fixes are released for the latest version only while the project is pre-1.0.

## Reporting a vulnerability

Please use [private vulnerability reporting](https://github.com/Medzoner/whyor/security/advisories/new)
rather than a public issue. Include the whyor and Go versions, a minimal
reproduction and the impact you expect. Do not include credentials or private
application code.

You can expect an answer within a week. This is a volunteer project and offers
no bounty.

## Scope

whyor is a development tool: it loads the packages you point it at with the Go
toolchain and writes files next to them. Run it only on code you trust, as you
would `go build`. Relevant reports include writing outside the expected
files, overwriting files it does not own, or generated code that breaks a
[documented guarantee](docs/guarantees.md) with a security impact.

## Verifying a release

Releases after v0.12.1 carry a build provenance attestation:

```sh
gh attestation verify whyor_linux_amd64 --repo Medzoner/whyor
sha256sum --check --ignore-missing SHA256SUMS
```
