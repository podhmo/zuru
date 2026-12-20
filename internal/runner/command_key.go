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
	switch x := r.(type) {
	case *bytes.Buffer:
		return digestBytes(x.Bytes()), nil
	case *bytes.Reader:
		return digestSizedReaderAt(x, x.Size(), int64(x.Len()))
	case *strings.Reader:
		return digestSizedReaderAt(x, x.Size(), int64(x.Len()))
	}
	if s, ok := r.(io.Seeker); ok {
		pos, err := s.Seek(0, io.SeekCurrent)
		if err != nil {
			return "", fmt.Errorf("stdin is not replayable: seek current: %w", err)
		}
		h := sha256.New()
		_, readErr := io.Copy(h, r)
		_, seekErr := s.Seek(pos, io.SeekStart)
		if readErr != nil {
			return "", fmt.Errorf("stdin is not replayable: read: %w", readErr)
		}
		if seekErr != nil {
			return "", fmt.Errorf("stdin is not replayable: rewind: %w", seekErr)
		}
		return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
	}
	return "", fmt.Errorf("stdin is not replayable: streaming readers need a seekable or buffered reader")
}

func digestSizedReaderAt(r io.ReaderAt, size, remaining int64) (string, error) {
	off := size - remaining
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(r, off, remaining)); err != nil {
		return "", fmt.Errorf("stdin is not replayable: read: %w", err)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
