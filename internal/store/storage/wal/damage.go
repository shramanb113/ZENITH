package wal

// A crash can tear only the end of an append-only log. A record that fails its
// checksum with whole records after it is damage: stopping there, as for a torn
// tail, would throw away acknowledged writes.

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// span is the byte range of one valid entry.
type span struct{ from, to int64 }

// salvage looks past the first unreadable entry for whole
// entries. base is where rest starts in the file.
func salvage(rest []byte, base int64) (records []Record, spans []span) {
	const minBody = 15
	for p := 1; p+headerSize+minBody <= len(rest); p++ {
		n := int(binary.LittleEndian.Uint32(rest[p+crcSize:]))
		if n < minBody || n > len(rest)-p-headerSize {
			continue
		}
		body := rest[p+headerSize : p+headerSize+n]
		// The cheap structural tests first: nearly every offset fails them, so
		// few pay for a checksum.
		keyLen := int(binary.LittleEndian.Uint16(body[9:]))
		valLen := int(binary.LittleEndian.Uint32(body[11:]))
		if !OpType(body[8]).Valid() || keyLen+valLen != n-minBody {
			continue
		}
		if crc32.ChecksumIEEE(rest[p+crcSize:p+headerSize+n]) != binary.LittleEndian.Uint32(rest[p:]) {
			continue
		}
		rec, err := decodeRecord(body)
		if err != nil {
			continue
		}
		records = append(records, rec)
		spans = append(spans, span{base + int64(p), base + int64(p+headerSize+n)})
		p += headerSize + n - 1
	}
	return records, spans
}

// keepDamaged copies the damaged log to the first free <path>.damaged-N.
func keepDamaged(path string, data []byte) (string, error) {
	for i := 1; ; i++ {
		dst := fmt.Sprintf("%s.damaged-%d", path, i)
		f, err := fsx.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return "", err
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return "", err
		}
		return dst, f.Close()
	}
}

// repair preserves the log at path and rewrites it from its whole entries, if
// entries follow an unreadable one. A torn tail is left alone.
func repair(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	_, end, err := Recover(f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(end, io.SeekStart); err != nil {
		return err
	}
	rest, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	_, spans := salvage(rest, end)
	if len(spans) == 0 {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	f.Close() // Windows cannot rename over an open file

	kept, err := keepDamaged(path, data)
	if err != nil {
		return fmt.Errorf("wal: keep a copy of the damaged log: %w", err)
	}
	good := append([]byte(nil), data[:end]...)
	for _, s := range spans {
		good = append(good, data[s.from:s.to]...)
	}
	tmp := path + ".repair"
	out, err := fsx.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := out.Write(good); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := fsx.Rename(tmp, path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	slog.Error("wal: the log is damaged in the middle; the unreadable records are lost, the rest were kept",
		"log", path, "original_kept_as", kept, "records_after_the_damage", len(spans))
	return nil
}
