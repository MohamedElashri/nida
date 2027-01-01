# Third-party code

Nida runs Pele in goja at build time to convert Mermaid diagrams to SVG.
It renders TeX to MathML with gomathgo, pinned in `go.mod`. The math
stylesheets in `internal/bundled/files/math/` are maintained in Nida.

## Pele in `js/`

`js/package.json` and `js/package-lock.json` pin the Pele npm package for
Dependabot. Nida builds and runs without Node.

`make vendor-js` (`go run ./scripts/vendorjs`) downloads the Pele tarball,
checks it against the lockfile's integrity hash, and writes:

| File | From |
| --- | --- |
| `internal/diagram/files/pele.global.js.gz` | `pele/dist/pele.global.js`, gzipped |
| `internal/diagram/files/LICENSE` | `pele/LICENSE` |

For an eligible Dependabot pull request, CI runs the base revision's vendor
script against the updated lockfile and pushes the generated files to the
branch. A Pele update can change diagram layouts.

## Latin Modern Math

`scripts/vendorjs` pins the Latin Modern Math WOFF2 file and its GUST Font
License by URL and SHA-256. `make vendor-js` downloads them to
`internal/bundled/files/math/` when they are missing or differ from the pin.

## goja: `goja/` and `goja.patch`

`goja/` is upstream goja at the version `goja.version` pins, without tests
or its `go.mod`, with `goja.patch` applied. It is part of the nida module:
`scripts/vendorgoja` rewrites goja's imports of its own packages, such as
`github.com/dop251/goja/parser`, to
`github.com/MohamedElashri/nida/third_party/goja/parser`, and Nida imports
`github.com/MohamedElashri/nida/third_party/goja`. goja's dependencies
(`regexp2`, `sourcemap`, `pprof`, `x/text`) are required by nida's `go.mod`.

Do not point `go.mod` at the copy with a `replace` directive instead. Go
refuses to `go install github.com/MohamedElashri/nida/cmd/nida@latest` from
a module whose `go.mod` has one; 0.8.1 shipped that way and could not be
installed.

The patch, described at its top:

- makes `String.prototype.localeCompare` compare code points instead of
  using `golang.org/x/text/collate`. Pele does not call `localeCompare`,
  and the collation tables would add 1.3 MB to the binary.
- fixes integer conversions that CodeQL flags and that go wrong where `int`
  is 32 bits, such as a `toString` radix that truncates before its range
  check.
- uses goja's ECMAScript `ToUint32` implementation for the narrower
  conversions, preserving wraparound for numbers outside the range of
  `int64`. `String.fromCodePoint` checks the numeric value before
  converting it to a rune.

`scripts/vendorgoja` then adds a build constraint to every file so goja
builds only on 64-bit platforms (amd64, arm64, mips64, ppc64, riscv64,
s390x, and wasm), and writes `nida_requires_64bit.go`, which makes a build
anywhere else fail with `undefined: nida_requires_a_64_bit_platform`. goja
converts `int64` to `int` throughout, which only loses data where
`int` is 32 bits. Each file carries both `//go:build` and `// +build`
lines, because CodeQL reads only the second. `loong64` is left out because
CodeQL does not know it, and would then ignore the whole constraint.

goja is not in `go.mod`, so Dependabot does not see it. Instead
`.github/workflows/goja.yml` checks upstream every Monday, tries the patch,
and opens or updates an "Update vendored goja" issue. To update:

```sh
make goja-update               # or GOJA=<commit or pseudo-version>
go test ./...
```

This writes the new version to `goja.version`, rebuilds `goja/`, and runs
`go mod tidy` in case goja's dependencies changed. Commit the changes to the pin, generated tree, and module files together.

If the patch no longer applies, edit `goja.patch` against the new upstream
files (it is a plain unified diff with `a/` and `b/` paths, made without the
generated build constraints) and run the command again. Before changing the
patch, run goja's own tests and the TC39 test262 suite against it: copy the
upstream module with its tests, `git apply` the patch, run
`.tc39_test262_checkout.sh`, then `go test ./...`. CI runs `go run ./scripts/vendorgoja -check`, which fails if
`goja/` is edited by hand.
