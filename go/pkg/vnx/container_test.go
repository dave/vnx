package vnx

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"
)

func makeZip(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const minimalDoc = `{"vnx":"0.11.0","points":[{"name":"test","at":[0,0]}]}`

// rootName is the name of the one point each test document carries, which is
// how a test tells which entry was read as the root document.
func rootName(d *Document) string {
	if len(d.Points) == 0 {
		return ""
	}
	return d.Points[0].Name
}

func TestContainerPrefersDocAtRoot(t *testing.T) {
	z := makeZip(t, [][2]string{{"other.vnx", `{"vnx":"0.11.0","points":[{"name":"other","at":[0,0]}]}`}, {"doc.vnx", minimalDoc}})
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if rootName(c.Document) != "test" {
		t.Fatalf("picked the wrong entry: %q", rootName(c.Document))
	}
}

// The fallback is deliberate and Dave ruled it: a third-party writer not using
// the conventional root name is an EXPECTED absence, which is exactly where the
// house rule puts a fallback rather than an error.
func TestContainerFallsBackToFirstVnxInArchiveOrder(t *testing.T) {
	z := makeZip(t, [][2]string{{"a/first.vnx", minimalDoc}, {"b/second.vnx", `{"vnx":"0.11.0","points":[{"name":"second","at":[0,0]}]}`}})
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if rootName(c.Document) != "test" {
		t.Fatalf("archive order not honoured: %q", rootName(c.Document))
	}
}

// ⚠ importer/kmz.go's comment says "prefer doc.kml IN THE ROOT" but its code
// tests filepath.Base, which matches at any depth and lets the LAST match win.
// Copy the intent, not the code: doc.vnx in a subdirectory is NOT the root
// document, so a root .vnx that precedes it wins on archive order.
func TestSubdirectoryDocVnxDoesNotBeatARootEntryThatComesFirst(t *testing.T) {
	z := makeZip(t, [][2]string{{"root.vnx", minimalDoc}, {"nested/doc.vnx", `{"vnx":"0.11.0","points":[{"name":"nested","at":[0,0]}]}`}})
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if rootName(c.Document) != "test" {
		t.Fatalf("a nested doc.vnx must not be treated as the root document, got %q", rootName(c.Document))
	}
}

func TestContainerRootNameIsCaseInsensitive(t *testing.T) {
	z := makeZip(t, [][2]string{{"other.vnx", `{"vnx":"0.11.0","points":[{"name":"other","at":[0,0]}]}`}, {"DOC.VNX", minimalDoc}})
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if rootName(c.Document) != "test" {
		t.Fatalf("got %q", rootName(c.Document))
	}
}

// Duplicate entry names resolve differently in Go and Python, so one archive
// would yield different documents in different languages. Refused, not
// arbitrated.
func TestDuplicateEntriesRefused(t *testing.T) {
	z := makeZip(t, [][2]string{{"doc.vnx", minimalDoc}, {"doc.vnx", `{"vnx":"0.11.0","points":[{"name":"twin","at":[0,0]}]}`}})
	if _, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z))); err == nil {
		t.Fatal("duplicate entry names must be refused")
	}
}

// Zip-slip. kmz.go is safe only because it never extracts; VNZ with attachments
// will, so the paths are checked at read time rather than at extract time.
func TestUnsafePathsRefused(t *testing.T) {
	for _, bad := range []string{"../escape.png", "/absolute.png", `C:\drive.png`, "a/../../up.png"} {
		t.Run(bad, func(t *testing.T) {
			z := makeZip(t, [][2]string{{"doc.vnx", minimalDoc}, {bad, "payload"}})
			_, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
			if err == nil {
				t.Fatalf("unsafe path %q must be refused", bad)
			}
			if !strings.Contains(err.Error(), "path") {
				t.Fatalf("the error should name the problem, got %v", err)
			}
		})
	}
}

func TestContainerWithNoDocumentRefused(t *testing.T) {
	z := makeZip(t, [][2]string{{"readme.txt", "nothing here"}})
	if _, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z))); err == nil {
		t.Fatal("an archive with no .vnx entry must be refused")
	}
}

// TestContainerAttachmentsCarryTheirBytes.
//
// ⚠ THE CONTENT IS ASSERTED, NOT ONLY THE PATH. This test checked the name
// alone until 2026-09-12, and passed the whole time the library had no way at
// all to hand an attachment's bytes to a caller — a reader that listed the
// entries and threw the files away was indistinguishable from one that read
// them.
func TestContainerAttachmentsCarryTheirBytes(t *testing.T) {
	z := makeZip(t, [][2]string{{"doc.vnx", minimalDoc}, {"photos/summit.jpg", "jpeg"}})
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Attachments) != 1 || c.Attachments[0].Path != "photos/summit.jpg" {
		t.Fatalf("attachments = %v", c.Attachments)
	}
	body, err := c.Attachments[0].Bytes()
	if err != nil {
		t.Fatalf("the attachment was listed and then could not be produced: %v", err)
	}
	if got := string(body); got != "jpeg" {
		t.Errorf("attachment bytes = %q, want %q", got, "jpeg")
	}
	// The handle streams too, and the two must agree — a caller choosing Open
	// over Bytes must not get different content.
	rc, err := c.Attachments[0].Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	streamed, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	if string(streamed) != string(body) {
		t.Errorf("Open gave %q and Bytes gave %q", streamed, body)
	}
}

// A container is still a reader, so spec §6.3 binds: diagnostics come back
// ALONGSIDE the document. This is a regression test with a real history —
// DecodeContainer used to return the document and the attachment names only,
// discarding diagnostics behind a comment that pointed at a
// DecodeContainerWithDiagnostics nobody ever wrote. The effect was that `vnx
// validate` called a .vnz clean however broken the document inside it was, and
// nothing failed, because no test ever looked.
func TestContainerSurfacesDocumentDiagnostics(t *testing.T) {
	z := makeZip(t, [][2]string{{"doc.vnx", `{"vnx":"0.11.0","nmae":"typo"}`}})
	c, diags, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if c.Document == nil {
		t.Fatal("no document")
	}
	if len(diags) != 1 {
		t.Fatalf("got %d diagnostics, want the document's 1: %v", len(diags), diags)
	}
	if diags[0].Path != "/nmae" {
		t.Fatalf("diagnostic path = %q, want /nmae", diags[0].Path)
	}
}

// TestDecodeContainerDoesNotMaterialiseAttachments is the regression guard for
// the reason the handle exists.
//
// ⚠ IT MEASURES THE ALLOCATION RATHER THAN ASSERTING THE TYPE. A reader that
// returned handles and filled them by reading every attachment into a cache
// first would satisfy any assertion about the API's shape while costing exactly
// what the handle was introduced to stop. Measured on the change that
// introduced this: materialising five 10 MB attachments retained 50.0 MB and
// took peak heap from 50.3 MB to 157.6 MB.
//
// The bound is deliberately loose. What is being caught is a whole attachment
// becoming resident, which is three orders of magnitude above the streaming
// cost; a tight bound here would fail on an unrelated change to a buffer size
// and teach the next person to raise it.
func TestDecodeContainerDoesNotMaterialiseAttachments(t *testing.T) {
	const attachmentSize = 8 << 20
	big := string(make([]byte, attachmentSize))
	z := makeZip(t, [][2]string{{"doc.vnx", minimalDoc}, {"big.bin", big}})

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c, _, err := DecodeContainer(bytes.NewReader(z), int64(len(z)))
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Attachments) != 1 {
		t.Fatalf("attachments = %v, want the one that was written", c.Attachments)
	}
	const bound = attachmentSize / 4
	if grew := after.TotalAlloc - before.TotalAlloc; grew > bound {
		t.Errorf("decoding an archive with one %d-byte attachment allocated %d bytes, over the %d bound: "+
			"the attachment is being materialised rather than streamed", attachmentSize, grew, bound)
	}

	// ⚠ AND THE CONTENT IS STILL REACHABLE. Half of this guard is that nothing
	// was kept; the other half is that the handle still works, or the cheap
	// answer would be to return nothing at all.
	body, err := c.Attachments[0].Bytes()
	if err != nil {
		t.Fatalf("the handle could not produce the attachment: %v", err)
	}
	if len(body) != attachmentSize {
		t.Errorf("the handle produced %d bytes, want %d", len(body), attachmentSize)
	}
}

type rawZipEntry struct {
	name            string
	method          uint16
	payload         []byte // compressed (for deflate) or raw (for stored)
	uncompressed    uint64
	crc             uint32
	overrideOffset  *uint32
	skipLocalHeader bool
}

func buildRawZip(entries []rawZipEntry) []byte {
	var out, dir bytes.Buffer
	writeU16 := func(b *bytes.Buffer, v uint16) { _ = binary.Write(b, binary.LittleEndian, v) }
	writeU32 := func(b *bytes.Buffer, v uint32) { _ = binary.Write(b, binary.LittleEndian, v) }

	for _, e := range entries {
		off := uint32(out.Len())
		if !e.skipLocalHeader {
			writeU32(&out, sigLocalHeader)
			writeU16(&out, 20)
			writeU16(&out, zipFlagUTF8)
			writeU16(&out, e.method)
			writeU16(&out, 0)
			writeU16(&out, 0x0021)
			writeU32(&out, e.crc)
			writeU32(&out, uint32(len(e.payload)))
			writeU32(&out, uint32(e.uncompressed))
			writeU16(&out, uint16(len(e.name)))
			writeU16(&out, 0)
			out.WriteString(e.name)
			out.Write(e.payload)
		}
		if e.overrideOffset != nil {
			off = *e.overrideOffset
		}
		writeU32(&dir, sigCentralHeader)
		writeU16(&dir, 20)
		writeU16(&dir, 20)
		writeU16(&dir, zipFlagUTF8)
		writeU16(&dir, e.method)
		writeU16(&dir, 0)
		writeU16(&dir, 0x0021)
		writeU32(&dir, e.crc)
		writeU32(&dir, uint32(len(e.payload)))
		writeU32(&dir, uint32(e.uncompressed))
		writeU16(&dir, uint16(len(e.name)))
		writeU16(&dir, 0)
		writeU16(&dir, 0)
		writeU16(&dir, 0)
		writeU16(&dir, 0)
		writeU32(&dir, 0)
		writeU32(&dir, off)
		dir.WriteString(e.name)
	}

	dirOffset := uint32(out.Len())
	out.Write(dir.Bytes())

	writeU32(&out, sigEndOfDirectory)
	writeU16(&out, 0)
	writeU16(&out, 0)
	writeU16(&out, uint16(len(entries)))
	writeU16(&out, uint16(len(entries)))
	writeU32(&out, uint32(dir.Len()))
	writeU32(&out, dirOffset)
	writeU16(&out, 0)
	return out.Bytes()
}

func makeDeflatedRawEntry(t *testing.T, name string, raw []byte, crcOverride *uint32, uncompressedOverride *uint64) rawZipEntry {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	crc := crc32.ChecksumIEEE(raw)
	if crcOverride != nil {
		crc = *crcOverride
	}
	uncomp := uint64(len(raw))
	if uncompressedOverride != nil {
		uncomp = *uncompressedOverride
	}
	return rawZipEntry{
		name:         name,
		method:       zipMethodDeflate,
		payload:      buf.Bytes(),
		uncompressed: uncomp,
		crc:          crc,
	}
}

func makeStoredRawEntry(name string, raw []byte, crcOverride *uint32, uncompressedOverride *uint64) rawZipEntry {
	crc := crc32.ChecksumIEEE(raw)
	if crcOverride != nil {
		crc = *crcOverride
	}
	uncomp := uint64(len(raw))
	if uncompressedOverride != nil {
		uncomp = *uncompressedOverride
	}
	return rawZipEntry{
		name:         name,
		method:       zipMethodStored,
		payload:      raw,
		uncompressed: uncomp,
		crc:          crc,
	}
}

func TestPayloadBoundEdgeCases(t *testing.T) {
	t.Run("duplicate localOffsets and localOffset >= directoryOffset", func(t *testing.T) {
		zero := uint32(0)
		pastDir := uint32(100_000)
		z := buildRawZip([]rawZipEntry{
			makeStoredRawEntry("a.txt", []byte("alpha"), nil, nil),
			{
				name:            "a-dup-offset.txt",
				method:          zipMethodStored,
				payload:         []byte("alpha"),
				uncompressed:    5,
				crc:             crc32.ChecksumIEEE([]byte("alpha")),
				overrideOffset:  &zero,
				skipLocalHeader: true,
			},
			makeStoredRawEntry("b.txt", []byte("beta"), nil, nil),
			{
				name:            "past-dir.txt",
				method:          zipMethodStored,
				payload:         []byte("x"),
				uncompressed:    1,
				crc:             crc32.ChecksumIEEE([]byte("x")),
				overrideOffset:  &pastDir,
				skipLocalHeader: true,
			},
		})
		entries, err := readZipDirectory(bytes.NewReader(z), int64(len(z)))
		if err != nil {
			t.Fatalf("readZipDirectory: %v", err)
		}
		_, dirOff, _, err := findEndOfCentralDirectory(bytes.NewReader(z), int64(len(z)))
		if err != nil {
			t.Fatalf("findEndOfCentralDirectory: %v", err)
		}
		if entries[0].payloadBound != entries[2].localOffset {
			t.Errorf("entry 0 payloadBound = %d, want %d", entries[0].payloadBound, entries[2].localOffset)
		}
		if entries[1].payloadBound != entries[2].localOffset {
			t.Errorf("duplicate-offset entry 1 payloadBound = %d, want %d", entries[1].payloadBound, entries[2].localOffset)
		}
		if entries[2].payloadBound != dirOff {
			t.Errorf("entry 2 payloadBound = %d, want dirOff %d", entries[2].payloadBound, dirOff)
		}
		if entries[3].payloadBound != dirOff {
			t.Errorf("past-dir entry 3 payloadBound = %d, want dirOff %d", entries[3].payloadBound, dirOff)
		}
		if _, _, err := locateZipPayload(bytes.NewReader(z), entries[3]); !errors.Is(err, ErrContainer) {
			t.Errorf("locateZipPayload on localOffset >= payloadBound: got %v, want ErrContainer", err)
		}
	})

	t.Run("20000 entries O(N log N) performance and exact bounds", func(t *testing.T) {
		const count = 20_000
		specs := make([]rawZipEntry, count)
		for i := range count {
			specs[i] = makeStoredRawEntry(fmt.Sprintf("f%05d", i), []byte("x"), nil, nil)
		}
		z := buildRawZip(specs)
		start := time.Now()
		entries, err := readZipDirectory(bytes.NewReader(z), int64(len(z)))
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("readZipDirectory(%d entries): %v", count, err)
		}
		if len(entries) != count {
			t.Fatalf("got %d entries, want %d", len(entries), count)
		}
		for i := range count - 1 {
			if entries[i].payloadBound != entries[i+1].localOffset {
				t.Fatalf("entry %d payloadBound = %d, want %d", i, entries[i].payloadBound, entries[i+1].localOffset)
			}
		}
		if elapsed > 5*time.Second {
			t.Errorf("readZipDirectory(%d entries) took %v; expected O(N log N) well under 5s", count, elapsed)
		}
	})
}

func TestOpenZipEntryMaxBytesBypass(t *testing.T) {
	const maxBytes = 64

	t.Run("deflate exact maxBytes succeeds", func(t *testing.T) {
		payload := bytes.Repeat([]byte("a"), maxBytes)
		z := buildRawZip([]rawZipEntry{makeDeflatedRawEntry(t, "ok.bin", payload, nil, nil)})
		entries, err := readZipDirectory(bytes.NewReader(z), int64(len(z)))
		if err != nil {
			t.Fatal(err)
		}
		rc, err := openZipEntry(bytes.NewReader(z), entries[0], maxBytes)
		if err != nil {
			t.Fatalf("openZipEntry: %v", err)
		}
		defer rc.Close()
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("got %d bytes, want %d", len(got), len(payload))
		}
	})

	t.Run("deflate maxBytes+1 fails immediately", func(t *testing.T) {
		payload := bytes.Repeat([]byte("b"), maxBytes+1)
		for _, tc := range []struct {
			name     string
			declared uint64
		}{
			{"declared matches maxBytes+1", maxBytes + 1},
			{"declared lies as maxBytes", maxBytes},
			{"declared MaxUint64", math.MaxUint64},
		} {
			t.Run(tc.name, func(t *testing.T) {
				z := buildRawZip([]rawZipEntry{makeDeflatedRawEntry(t, "over.bin", payload, nil, nil)})
				entries, err := readZipDirectory(bytes.NewReader(z), int64(len(z)))
				if err != nil {
					t.Fatal(err)
				}
				entries[0].uncompressed = tc.declared
				rc, err := openZipEntry(bytes.NewReader(z), entries[0], maxBytes)
				if err != nil {
					t.Fatalf("openZipEntry: %v", err)
				}
				defer rc.Close()
				_, err = io.ReadAll(rc)
				if !errors.Is(err, ErrContainer) {
					t.Fatalf("got err=%v, want ErrContainer", err)
				}
				if !isLimitExceeded(err) {
					t.Errorf("got err=%v, want limitExceeded error", err)
				}
				if rc.read != maxBytes+1 {
					t.Errorf("read %d bytes, want %d", rc.read, maxBytes+1)
				}
			})
		}
	})

	t.Run("stored maxBytes succeeds and maxBytes+1 fails immediately", func(t *testing.T) {
		okPayload := bytes.Repeat([]byte("c"), maxBytes)
		overPayload := bytes.Repeat([]byte("d"), maxBytes+1)
		tinyDeclared := uint64(1)
		z := buildRawZip([]rawZipEntry{
			makeStoredRawEntry("ok.bin", okPayload, nil, nil),
			makeStoredRawEntry("over.bin", overPayload, nil, &tinyDeclared),
		})
		entries, err := readZipDirectory(bytes.NewReader(z), int64(len(z)))
		if err != nil {
			t.Fatal(err)
		}
		rc, err := openZipEntry(bytes.NewReader(z), entries[0], maxBytes)
		if err != nil {
			t.Fatalf("stored exact maxBytes: %v", err)
		}
		got, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || !bytes.Equal(got, okPayload) {
			t.Fatalf("stored exact maxBytes read: err=%v len=%d", err, len(got))
		}
		if _, err := openZipEntry(bytes.NewReader(z), entries[1], maxBytes); !errors.Is(err, ErrContainer) || !isLimitExceeded(err) {
			t.Fatalf("stored maxBytes+1 (even with tiny e.uncompressed): got err=%v, want limitExceeded ErrContainer", err)
		}
	})
}

func TestReadZipDirectoryLimits(t *testing.T) {
	t.Run("maxCentralDirBytes exact succeeds and +1 fails", func(t *testing.T) {
		z := buildRawZip([]rawZipEntry{
			makeStoredRawEntry("a.txt", []byte("alpha"), nil, nil),
			makeStoredRawEntry("b.txt", []byte("beta"), nil, nil),
		})
		r := bytes.NewReader(z)
		_, _, dirSize, err := findEndOfCentralDirectory(r, int64(len(z)))
		if err != nil {
			t.Fatalf("findEndOfCentralDirectory: %v", err)
		}
		entries, err := readZipDirectoryWithLimits(r, int64(len(z)), dirSize, maxZipEntries)
		if err != nil {
			t.Fatalf("at exact maxCentralDirBytes (%d): %v", dirSize, err)
		}
		if len(entries) != 2 {
			t.Fatalf("got %d entries, want 2", len(entries))
		}
		_, err = readZipDirectoryWithLimits(r, int64(len(z)), dirSize-1, maxZipEntries)
		if !errors.Is(err, ErrContainer) {
			t.Fatalf("over maxCentralDirBytes: got err=%v, want ErrContainer", err)
		}
		want := fmt.Sprintf("exceeding the %d-byte limit", dirSize-1)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("over maxCentralDirBytes: got err=%q, want substring %q", err.Error(), want)
		}
	})

	t.Run("maxZipEntries exact succeeds and +1 fails", func(t *testing.T) {
		z := buildRawZip([]rawZipEntry{
			makeStoredRawEntry("a.txt", []byte("1"), nil, nil),
			makeStoredRawEntry("b.txt", []byte("2"), nil, nil),
			makeStoredRawEntry("c.txt", []byte("3"), nil, nil),
		})
		r := bytes.NewReader(z)
		entries, err := readZipDirectoryWithLimits(r, int64(len(z)), maxCentralDirBytes, 3)
		if err != nil {
			t.Fatalf("at exact maxZipEntries (3): %v", err)
		}
		if len(entries) != 3 {
			t.Fatalf("got %d entries, want 3", len(entries))
		}
		_, err = readZipDirectoryWithLimits(r, int64(len(z)), maxCentralDirBytes, 2)
		if !errors.Is(err, ErrContainer) {
			t.Fatalf("over maxZipEntries: got err=%v, want ErrContainer", err)
		}
		const want = "exceeding the 2-entry limit"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("over maxZipEntries: got err=%q, want substring %q", err.Error(), want)
		}
	})
}

func TestContainerZipBombCaps(t *testing.T) {
	lim := containerLimits{
		maxRoot:       512,
		maxAttachment: 256,
		maxTotal:      600,
	}

	t.Run("root zip bomb refused", func(t *testing.T) {
		bigDoc := `{"vnx":"0.11.0","org.example.pad":"` + strings.Repeat("A", 1024) + `"}`
		z := buildRawZip([]rawZipEntry{
			makeDeflatedRawEntry(t, "doc.vnx", []byte(bigDoc), nil, nil),
		})
		_, _, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
		if !errors.Is(err, ErrContainer) {
			t.Fatalf("root zip bomb: got err=%v, want ErrContainer", err)
		}
	})

	t.Run("single attachment exceeding maxAttachment within maxTotal dropped", func(t *testing.T) {
		z := buildRawZip([]rawZipEntry{
			makeStoredRawEntry("doc.vnx", []byte(minimalDoc), nil, nil),
			makeDeflatedRawEntry(t, "bomb.bin", bytes.Repeat([]byte("Z"), 4096), nil, nil),
		})
		c, diags, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
		if err != nil {
			t.Fatalf("expected document with dropped oversized attachment, got err=%v", err)
		}
		if len(c.Attachments) != 0 {
			t.Fatalf("attachments = %v, want empty", c.Attachments)
		}
		if len(diags) != 1 || diags[0].Code != CodeAttachmentUnreadable {
			t.Fatalf("diags = %v, want 1 attachment-unreadable", diags)
		}
	})

	t.Run("multi-attachment cumulative deflated bomb refused", func(t *testing.T) {
		entries := []rawZipEntry{makeStoredRawEntry("doc.vnx", []byte(minimalDoc), nil, nil)}
		for i := range 4 {
			entries = append(entries, makeDeflatedRawEntry(t, fmt.Sprintf("a%d.bin", i), bytes.Repeat([]byte("X"), 200), nil, nil))
		}
		z := buildRawZip(entries)
		_, _, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
		if !errors.Is(err, ErrContainer) {
			t.Fatalf("cumulative deflated bomb: got err=%v, want ErrContainer", err)
		}
	})

	t.Run("multi-attachment cumulative stored bomb refused", func(t *testing.T) {
		entries := []rawZipEntry{makeStoredRawEntry("doc.vnx", []byte(minimalDoc), nil, nil)}
		for i := range 4 {
			entries = append(entries, makeStoredRawEntry(fmt.Sprintf("s%d.bin", i), bytes.Repeat([]byte("Y"), 200), nil, nil))
		}
		z := buildRawZip(entries)
		_, _, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
		if !errors.Is(err, ErrContainer) {
			t.Fatalf("cumulative stored bomb: got err=%v, want ErrContainer", err)
		}
	})
}

func TestContainerCorruptAttachmentBudget(t *testing.T) {
	lim := containerLimits{
		maxRoot:       512,
		maxAttachment: 256,
		maxTotal:      600,
	}
	wrongCRC := uint32(0xdeadbeef)
	entries := []rawZipEntry{makeStoredRawEntry("doc.vnx", []byte(minimalDoc), nil, nil)}
	for i := range 5 {
		entries = append(entries, makeDeflatedRawEntry(t, fmt.Sprintf("corrupt%d.bin", i), bytes.Repeat([]byte("Q"), 200), &wrongCRC, nil))
	}
	z := buildRawZip(entries)
	_, _, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
	if !errors.Is(err, ErrContainer) {
		t.Fatalf("corrupt-CRC cumulative DoS: got err=%v, want ErrContainer", err)
	}
}

func TestContainerAttachmentOpenCap(t *testing.T) {
	payload := bytes.Repeat([]byte("M"), 200)
	z := buildRawZip([]rawZipEntry{
		makeStoredRawEntry("doc.vnx", []byte(minimalDoc), nil, nil),
		makeDeflatedRawEntry(t, "deflated.bin", payload, nil, nil),
		makeStoredRawEntry("stored.bin", payload, nil, nil),
	})
	lim := containerLimits{
		maxRoot:       512,
		maxAttachment: 256,
		maxTotal:      1024,
	}
	c, _, err := decodeContainerWithLimits(bytes.NewReader(z), int64(len(z)), lim)
	if err != nil {
		t.Fatalf("decodeContainerWithLimits: %v", err)
	}
	if len(c.Attachments) != 2 {
		t.Fatalf("got %d attachments, want 2", len(c.Attachments))
	}
	for i := range c.Attachments {
		if c.Attachments[i].maxBytes != lim.maxAttachment {
			t.Errorf("attachment %q maxBytes = %d, want %d", c.Attachments[i].Path, c.Attachments[i].maxBytes, lim.maxAttachment)
		}
		// Tighten the handle's cap below its payload size to verify Open() and
		// Bytes() enforce maxBytes on both deflated and stored paths.
		tight := c.Attachments[i]
		tight.maxBytes = 100
		if _, err := tight.Bytes(); !errors.Is(err, ErrContainer) {
			t.Errorf("attachment %q Bytes() over cap: got err=%v, want ErrContainer", tight.Path, err)
		}
		rc, openErr := tight.Open()
		if openErr == nil {
			_, readErr := io.ReadAll(rc)
			rc.Close()
			if !errors.Is(readErr, ErrContainer) {
				t.Errorf("attachment %q Open()+ReadAll over cap: got err=%v, want ErrContainer", tight.Path, readErr)
			}
		} else if !errors.Is(openErr, ErrContainer) {
			t.Errorf("attachment %q Open() over cap: got err=%v, want ErrContainer", tight.Path, openErr)
		}
	}
}
