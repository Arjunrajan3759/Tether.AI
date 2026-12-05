# WebP decoder provenance

These four packages are the pure-Go WebP decoder and its dependencies from
golang.org/x/image **v0.48.0**, commit
`884d13f747188b6b8581f58ddb403e7a98874f3c` (BSD-3-Clause; LICENSE retained).

Source: https://go.googlesource.com/image/+/refs/tags/v0.48.0/

Only non-test Go files from webp, riff, vp8 and vp8l are included. Changes to
upstream files are limited to replacing import paths and canonical import comments
with `github.com/tether-ai/tether/internal/attachment/imagecodec/...`.
The crafted `webp/testdata/large-huffman-index.lossless.webp.bz2` fixture is also
copied from upstream testdata under the same license; a local regression test
checks that unused Huffman groups are rejected without excessive allocation.

The upstream module as a whole requires a newer Go release; these decoder
packages use APIs/syntax compatible with this application's Go 1.22 baseline.
Keeping the current decoder source avoids pinning an older decoder with known
VP8/VP8L allocation/size defects. There is no CGO, dynamic library or external
program dependency. Decoder calls are additionally guarded by M3's encoded-byte,
dimension/pixel, output-byte, count and cancellation limits.

When updating, copy the same packages from a tagged upstream release, preserve
LICENSE, rewrite only the import prefix, update the version/commit here, inspect
the diff and run the image/vision tests and cross-build gates. The upstream source
includes the canvas/frame-size and unused-Huffman-group fixes referenced in
GO-2026-5061 and GO-2026-6222. No other x/image packages are incorporated.
