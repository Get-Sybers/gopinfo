# Changelog

All notable changes are documented here, following
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- CI calls BalrogsGate v0.8.0 (was v0.5.0).

## [0.8.1] - 2026-12-26

Three things that a file in the evidence could do to every tool which reads it with
gopinfo. The fuzz tests of godaemonhunter and gowindowlicker found them.

### Added

- **Fuzz tests** for property lists and for times. A property list gives a value or an
  error, and no more text than the file accounts for. The text of a time is read back as
  the same time, and of two times the later never sorts first.

### Fixed

- **A property list of 41 bytes ended the run** with a panic. Its offset table lay near
  2^64, where the sum with its length is small again. Any user of a Mac can put one into
  `~/Library/LaunchAgents`.
- **A property list of 371 bytes could unfold to 150 MB of text**, and one of 32 KB to a
  gigabyte, by referring to one text from many places. That is an error now, beyond 32
  times the size of the file and 1 MiB.
- **A time after the year 9999 or before the year 0 has no text any more.** It had one
  with another number of digits, which sorts wrong and which nothing reads back. A number
  of days or seconds far out of range could even come out as a time of our days.
- **A name that `knowledge` takes from the evidence has 255 bytes at most**, of a host, an
  account, a group, a time zone or a system. It goes onto every record: an
  `/etc/hostname` of 60 KB made 116 MB out of 68 KB of log.

## [0.8.0] - 2026-12-26

**An input could keep another from being looked at, by its name alone.** Raise this in
every tool that is built on `batch`, `framework` or `diskimage`, and run it again over
evidence whose names you do not trust.

### Added

- `toolkit.FoldNames`, `toolkit.SeparateNames` and `diskimage.ImageItemNames` name the
  output folders of all inputs of a run together, so that no two share one.
- **A fuzz test for these names**: whatever the evidence is called, each input has a
  folder of its own, directly below the output root, and the same one in every run.
- **The practices of the [OpenSSF](https://openssf.org/).** Its Scorecard runs every
  week and shows what it finds under *Security, Code scanning*. `SECURITY.md` says by
  when a report is answered, and GitHub's form for a private report is switched on. The
  scan reads a clone, because GitHub's archive of this repository leaves out `.github/`.

### Fixed

- **Both batch runtimes skipped an input whose name folds to that of another one.**
  `a b` and `a_b` had the folder `a_b`, so the second counted as "output exists" and the
  run still said `ok`. Each of them now has a hash of its path behind its name. An input
  whose name is its own keeps the folder it had.
- A long name was cut in the middle of a character, so the summary line named another
  folder than the one on disk. A folder whose name starts with two dots was taken to lie
  outside the input. An input called `.pcap` had its output in the output root itself.

## [0.7.1] - 2026-12-26

### Added

- **MIT licence.** `LICENSE` (MIT, Copyright (c) 2026 Get-Sybers), the same text as gomount's, and a
  licence section in the README. The `structlint` warning for a missing `LICENSE` clears.

### Changed

- **CI is a caller of BalrogsGate.** `.github/workflows/ci.yml` calls BalrogsGate's reusable
  workflows at a pinned release: the lint and docs tiers, the Go gate (structure, gofmt, vet, tidy,
  golangci-lint, build and test on two platforms, a build for `windows/amd64` and `darwin/arm64`,
  the `go generate` check, govulncheck), the verdict behind `all_green`, and the release of a
  raised version. The release job reads the newest version section of this file and holds
  `gopinfo.go` to it, so `scripts/release.sh` is gone. `make conform` stays as the gate on a
  developer's machine. The configuration the lint and docs tiers read is new under `.github/`.
- **A weekly "Update pins" workflow.** `.github/workflows/update.yml` calls BalrogsGate's update
  workflow every Monday: the hook revisions in `.github/.pre-commit-config.yaml` move to the newest
  release at least seven days old and the `go` directive to the newest Go, in one signed pull
  request that the gate then judges.
- CI calls BalrogsGate v0.4.0 (was v0.2.0).

### Fixed

- **`scripts/go-conform.sh` could skip the `go generate` drift check.** It tested for a directive
  with a pipe that ended in `grep -q`, which under `pipefail` is a race: a module with a directive
  could be taken for one without. The files are listed first now and the list is tested.
  `scripts/structlint.sh` reads `go.mod`'s JSON from a here-string for the same reason. shellcheck
  0.12 reports both, and the weekly pin raise brings that version.

### Security

- **The `go` directive is 1.27.5.** Go 1.27.1's `encoding/json` carries GO-2026-7038 (excessive
  memory use while decoding), which `record`, `plist` and `report` reach. The vulnerability job that
  was here ran on the newest Go whatever `go.mod` named, so it never saw this. BalrogsGate's Go
  gate checks with the Go that `go.mod` names.

## [0.7.0] - 2026-12-24

### Added

- `fileformat`: `Result.Document` has the title and the author a PDF gives itself, as UTF-8 without
  control characters. They come from the last document information dictionary, in an object stream too,
  and from the XMP metadata where that has none. Text strings are decoded by their byte order mark,
  as UTF-16 or UTF-8, and as PDFDocEncoding without one. `TitleUnreadable` and `AuthorUnreadable` tell
  a value that could not be decoded or reached from none. An encrypted PDF gives neither (#13).

## [0.5.1] - 2026-12-22

### Fixed

- `plist`: a crafted binary property list of a few hundred bytes could keep `Decode` busy without end,
  by arrays or dicts that each refer to the next one twice. What such sharing may add is now bounded,
  and past the bound the file is an error. A file that refers to each array and dict once is never
  refused, whatever its size. A string or data referred to from many places is decoded once.

## [0.5.0] - 2026-12-22

### Added

- `fileformat`: names the format of an ebook, comic or audiobook by its
  content, never its name: EPUB, MOBI/AZW, KF8 (AZW3), PalmDoc, PDF, FB2 (also
  zipped), DjVu, LIT, CBZ, CBR, CB7, M4B, M4A and MP3, and `unknown` for what
  is none of them. Beside the format it signals encryption or DRM, truncation,
  a structure that does not hold, a name the content contradicts, and a bound
  that stopped the checks. One bounded forward pass serves a file and a
  `tarstream` entry alike (#9).
- `fileformat`: the archive and compressed-stream detection that `gomount` had
  of its own, for it to import: ZIP, RAR, RAR 5, 7z, tar, CAB, ISO 9660, UDF,
  gzip, bzip2, xz, zstd, lzip, LZMA, LZ4 and compress, and the names of a
  compressed tar. `Sniff` and `Detect` name a format by the head of a file,
  `ISOSize` reads the length an image declares, `Format` has `Container`,
  `Compression` and `Tarred`, and the signals include `unsupported`, for a
  reader that meets a method it does not know.
- CI releases a new version by itself: once every check has passed on `main`,
  a version in `gopinfo.go` that has no tag yet gets its tag and its GitHub
  release (`scripts/release.sh`).

## [0.4.0] - 2026-10-21

Merged to `main` but never tagged: 0.5.0 is the first release that carries it.

### Added

- The batch analogue of the `framework` stamp hook of 0.3.0, on the `batch`
  runtime (`Tool.Stamp`, same signature): a binding may supply a per-item stamp — typically a
  registry-sourced spindle (`host.id` / `disk_serial` / `volume_guid` /
  `image_sha256`) the engine reads from byakugan's `L1-physical.db` — which the
  runtime merges beneath the stamp it resolves from the stage manifest and the
  knowledge store, then applies through the item's stamping `record.Writer`.
  The injection is fill-only (`record.Stamp.Fill`): it completes only the
  `Origin`/`Host` fields the manifest/knowledge join left blank and never
  overwrites them (decision 14), so on loose evidence the injected spindle
  becomes the record `Origin`, matching byakugan's own `l1physical.Stamp`.
  Opt-in; `gopinfo` stays stdlib-only — the SQLite-backed registry lives in
  byakugan's `go/l1physical` module, engine-side. The L1-physical phase-2
  injection point (byakugan#136).
- `record.Stamp.Fill`: a fill-only merge of two stamps (field by field across
  `Origin` and `Host`), the primitive the batch hook layers an injected
  spindle beneath the runtime-resolved stamp with.

## [0.3.0] - 2026-10-19

### Added

- Evidence-asset identity on the record envelope: `record.Origin` gains
  `ImageSHA256`, `DiskSerial`, `DiskID` (image/disk-scoped) and `VolumeGUID`,
  `PartGUID`, `PartOffset` (volume-scoped), additive and `omitempty`. The
  `record.Manifest` join reads the matching `gomount` manifest keys
  (`image_sha256`, `disk_serial`, `disk_id` on the path-less metadata row;
  `volume_guid`, `part_guid`, `part_offset` per row) and fills them
  fill-only-blank, exactly like the existing `image`/`volume`/`fsuuid`/`label`
  path (the frozen gopinfo↔gomount Origin field contract).
- An optional evidence-identity stamp hook on the `framework` runtime
  (`Tool.Stamp`, resolved per item and exposed on `Config.Stamp`): a bound
  tool that writes its own record files — gowindowlicker, signatures, zeek —
  can supply a per-item `Origin` and `Host` to brand its records with, the
  framework analogue of the batch runtime's manifest join. Opt-in; a tool that
  sets no hook is unaffected.
- The conformance gate of the get-sybers standard (DX_DFIR
  `docs/reference/build-and-test.md`): `make conform` (gofmt, vet, build,
  shuffled tests with coverage, `go mod tidy -diff`, cross-compile targets, a
  `go:generate` drift check and `scripts/structlint.sh`), `make lint`
  (golangci-lint v2, `.golangci.yml`) and `make vuln` (govulncheck), run by the
  `CI` workflow on pull requests and `main` with `all_green` as the one
  required status check.
- Repository hygiene: `.editorconfig`, `.gitattributes`, `.shellcheckrc`,
  Dependabot (actions and Go modules, weekly, grouped), `CODEOWNERS`, a
  security policy and a pull-request template.

### Fixed

- The stale `gopinfo.Version` constant (`0.1.0` → `0.3.0`), so the batch
  summary's `pinfo` key and `pinfo-report --version` report the real runtime
  version the record tree was produced by. 0.2.0 and 0.2.1 report `0.1.0`.
- The findings the new lint gate surfaced: unchecked writes made explicit,
  `errors.Is` for the `io.EOF` comparison in `plist`, and a test fixture built
  with `slices.Concat` instead of an aliasing `append`.

## [0.2.1] - 2026-10-03

### Changed

- The `go` directive is raised from 1.26.0 to 1.27.1 (#3).

## [0.2.0] - 2026-10-03

### Changed

- **The module path is `github.com/Get-Sybers/gopinfo`**, capitalised as the
  organisation is; it was `github.com/get-sybers/gopinfo`. Every import of the
  module has to follow.
- Package documentation describes a plain Go library, no longer one tied to
  container images. No behaviour changes.

## [0.1.0] - 2026-09-28

### Added

- `gopinfo` as a standalone module, standard library only: the shared core the
  get-sybers tools import instead of copying. Packages `framework`, `batch`,
  `record`, `diskimage`, `discover`, `knowledge`, `plist`, `families`,
  `tarstream`, `tstamp`, `toolkit` and `report`, and the `pinfo-report`
  command (#1).

[Unreleased]: https://github.com/Get-Sybers/gopinfo/compare/v0.7.1...HEAD
[0.7.1]: https://github.com/Get-Sybers/gopinfo/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/Get-Sybers/gopinfo/compare/v0.5.1...v0.7.0
[0.5.1]: https://github.com/Get-Sybers/gopinfo/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/Get-Sybers/gopinfo/compare/78a7f41...v0.5.0
[0.4.0]: https://github.com/Get-Sybers/gopinfo/compare/v0.3.0...78a7f41
[0.3.0]: https://github.com/Get-Sybers/gopinfo/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/Get-Sybers/gopinfo/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/Get-Sybers/gopinfo/releases/tag/v0.2.0
[0.1.0]: https://github.com/Get-Sybers/gopinfo/releases/tag/v0.1.0
