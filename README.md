# gopinfo

A Go port of the [log2timeline/plaso](https://github.com/log2timeline/plaso)
`pinfo` idea, and the **shared core** of the get-sybers DFIR Go tooling.

`gopinfo` is one importable module — `github.com/Get-Sybers/gopinfo` — that the
tools (`gowindowlicker`, `godaemonhunter`, `gomount`, …) import instead of
copying shared code between repositories (see `go-standards.md` §7). It is
**standard library only**: no external dependencies.

## Install

```bash
go get github.com/Get-Sybers/gopinfo@latest
```

```go
import "github.com/Get-Sybers/gopinfo/framework"
```

## Packages

| Package | Purpose |
| --- | --- |
| `framework` | the batch runtime the get-sybers tools share: env contract, discovery loop, record files, idempotency, one summary line, exit codes |
| `batch` | the batch runtime whose `Process` writes through a provenance-stamping `*record.Writer` |
| `record` | the common record shape and writer of the Linux Go tools |
| `diskimage` | disk-image discovery, selection, naming and materialise, shared by the image-consuming tools |
| `discover` | shared input-discovery helpers: deterministic ordering and compressed-stream sniffing |
| `fileformat` | names a file's real format by content (ebooks, comics, audiobooks, archives, compressed streams), and what is wrong with it: encrypted, truncated, misnamed |
| `knowledge` | the image's Layer-1 knowledge store |
| `plist` | decodes Apple property lists — the XML and binary forms |
| `families` | the typed-event engine of the Linux matrix |
| `tarstream` | consumes the `gomount stream` pipe (a tar archive on stdin) |
| `tstamp` | normalises artefact timestamps to the envelope's ISO 8601 form |
| `toolkit` | small, behaviour-identical primitives shared across the batch runtimes |
| `report` | answers "what did this evidence produce?" over a tool run |

The `cmd/pinfo-report` command prints a run's report. See each package's doc
comment for detail.

## Identifying a download by its content

`fileformat` names a file's format from its bytes and never from its name,
over any `io.Reader`: a file, or an entry of `gomount stream`'s tar.

```go
err := tarstream.Each(os.Stdin, func(e tarstream.Entry) error {
    r, err := fileformat.Identify(e.R, fileformat.Options{Name: e.Name, Size: e.Size})
    if err != nil {
        return err // a failed read; a damaged file is a signal
    }
    if r.Format == fileformat.Unknown || r.Has(fileformat.Encrypted) || r.Has(fileformat.Mismatch) {
        quarantine(e.Name, r)
    }
    return nil
})
```

| `Format` | |
| --- | --- |
| `epub` `mobi` `kf8` `mobi+kf8` `palmdoc` `pdf` `fb2` `fb2.zip` `djvu` `lit` | ebooks; `kf8` is AZW3, `mobi+kf8` a file holding both |
| `cbz` `cbr` `cb7` | an archive whose members are images, with nothing beside them but the likes of `ComicInfo.xml` |
| `m4b` `m4a` `mp3` | audio |
| `zip` `rar` `rar5` `7z` `tar` `cab` `iso9660` `udf` | another archive |
| `gzip` `bzip2` `xz` `zstd` `lzip` `lzma` `lz4` `compress` | a compressed stream; `tar.gz` to `tar.Z` name one that holds a tar, for a caller that has unpacked it |
| `mp4` `pe` | another MP4, a Windows program |
| `unknown` | none of these |

| `Signal` | |
| --- | --- |
| `encrypted` | a password, or DRM: a PDF's `/Encrypt`, a MOBI's encryption type, an EPUB's `encryption.xml` when it covers more than fonts, protected tracks, locked archive members |
| `truncated` | the file ends before its own structure does |
| `corrupt` | that structure does not hold |
| `unsupported` | for whoever unpacks the contents: a method it does not know. `Identify` never gives it |
| `name_mismatch` | the content contradicts the extension in `Options.Name`, if one was given |
| `limit` | a bound, `Options.MaxRead` among them, stopped the checks, so a missing signal proves nothing |

Memory stays bounded; a stream is read through to its end, where most of the
signals are, and a seekable file is skipped through. The package comment lists
what is not seen, such as compressed RAR and 7z members being judged by their
names alone.

Of a PDF, `Result.Document` has the `Title` and the `Author` the file gives
itself, as UTF-8 in one line without control characters: from the document
information dictionary, and from the XMP metadata where that has none.
`TitleUnreadable` and `AuthorUnreadable` tell a value that is no valid text, or
could not be reached, from none at all. An encrypted PDF's stay empty beside
its `encrypted` signal.

Tar, CAB, ISO 9660, UDF and the compressed streams are named by their head
alone: no signal says whether they are whole.

`Sniff` names a format by the first `SniffLen` bytes, and `Detect` by those of
an `io.ReaderAt`. They see the container, so an EPUB is a `zip`;
`Format.Container` is empty for what is no archive or compressed stream. The
names and signals are the ones `gomount` reports, for it to import.

## Evidence-asset identity on the record envelope

Every record's `Origin` can carry the identity of the evidence asset it came
from, joined from the stage manifest (`materialise.jsonl`) at one shared stamp
site — tool code never computes it. Alongside the existing `Image`, `Volume`,
`FSUUID` and `Label`, `Origin` carries (additive, `omitempty`):

| Field | Scope | Meaning |
| --- | --- | --- |
| `ImageSHA256` | image | sha256 of the acquisition/container bytes |
| `DiskSerial` | image | drive/device serial (EWF `sn`, VM container uuid); omitted for raw/dd/QCOW2 |
| `DiskID` | disk | GPT disk GUID, or MBR disk signature (hex) |
| `VolumeGUID` | volume | volume GUID identity: Linux/mac `FSUUID` when it is a canonical 128-bit UUID; empty on Windows at extraction |
| `PartGUID` | volume | GPT unique partition GUID; omitted on MBR |
| `PartOffset` | volume | partition byte offset |

A field absent for a format or OS is omitted, never faked. The host's own
identity is **not** an `Origin` field — it rides `Host.MachineID`. `gomount`
writes the matching manifest keys (`image_sha256`, `disk_serial`, `disk_id` on
the path-less metadata row; `volume_guid`, `part_guid`, `part_offset` per row),
which `record.Manifest` fills fill-only-blank — the frozen gopinfo↔gomount
Origin field contract.

Tools built on the `framework` runtime (those that write their own record
files rather than through a stamping `record.Writer`) can opt in to the same
provenance by setting `Tool.Stamp`: the runtime resolves it per item and
exposes the `Origin` and `Host` on `Config.Stamp`.

## Build & test

Standard library only, so the module builds and tests standalone:

```bash
go build ./...
go vet ./...
go test ./...
```

## Consuming it locally (before a version is tagged)

Consumers pin a version with `require github.com/Get-Sybers/gopinfo vX.Y.Z`.
While iterating across sibling checkouts, add a local `replace` to the
consuming module — the get-sybers convention for in-development shared code
(`go-standards.md` §2):

```text
require github.com/Get-Sybers/gopinfo v0.0.0
replace github.com/Get-Sybers/gopinfo => ../gopinfo
```

Drop the `replace` once the version you need is tagged. Merging a pull request
that raises `Version` in `gopinfo.go` and adds that version's section to
`CHANGELOG.md` tags and releases it, once CI has passed on `main`.

## Licence

gopinfo is released under the [MIT licence](LICENSE).
