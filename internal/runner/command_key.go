package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func explicitEnvDigest(env []string) string {
	if env == nil {
		return ""
	}
	effective := map[string]string{}
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			key = entry
		}
		effective[key] = value
	}
	keys := make([]string, 0, len(effective))
	for key := range effective {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	canonical := make([]string, 0, len(keys))
	for _, key := range keys {
		canonical = append(canonical, key+"="+effective[key])
	}
	data, _ := json.Marshal(canonical)
	return digestBytes(data)
}

func stdinDigest(r io.Reader) (string, error) {
	if r == nil {
		return "", nil
	}
	readAll := func() ([]byte, error) {
		switch x := r.(type) {
		case *bytes.Buffer:
			return append([]byte(nil), x.Bytes()...), nil
		case *bytes.Reader:
			return readSizedReaderAt(x, x.Size(), int64(x.Len()))
		case *strings.Reader:
			return readSizedReaderAt(x, x.Size(), int64(x.Len()))
		}
		if s, ok := r.(io.Seeker); ok {
			pos, err := s.Seek(0, io.SeekCurrent)
			if err != nil {
				return nil, fmt.Errorf("stdin is not replayable: seek current: %w", err)
			}
			data, readErr := io.ReadAll(r)
			_, seekErr := s.Seek(pos, io.SeekStart)
			if readErr != nil {
				return nil, fmt.Errorf("stdin is not replayable: read: %w", readErr)
			}
			if seekErr != nil {
				return nil, fmt.Errorf("stdin is not replayable: rewind: %w", seekErr)
			}
			return data, nil
		}
		return nil, fmt.Errorf("stdin is not replayable: streaming readers need a seekable or buffered reader")
	}
	data, err := readAll()
	if err != nil {
		return "", err
	}
	return digestBytes(data), nil
}

func readSizedReaderAt(r io.ReaderAt, size, remaining int64) ([]byte, error) {
	off := size - remaining
	return io.ReadAll(io.NewSectionReader(r, off, remaining))
}
