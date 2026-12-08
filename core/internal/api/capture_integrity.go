package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentvault/core/internal/capturekey"
)

const maxIntegrityPayload = 64 * 1024

// readIntegrityPayload hashes the exact bounded request bytes, not a client
// supplied digest. Reject ambiguous JSON before any filesystem mutation.
func readIntegrityPayload(w http.ResponseWriter, r *http.Request, dst any) (string, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIntegrityPayload))
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", errors.New("invalid capture object")
	}
	seen := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return "", err
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return "", errors.New("duplicate capture field")
		}
		switch name {
		case "type", "title", "url", "text", "project", "tags", "external_id":
		default:
			return "", errors.New("unknown capture field")
		}
		seen[name] = true
		var value json.RawMessage
		if err = dec.Decode(&value); err != nil {
			return "", err
		}
		if bytes.Equal(value, []byte("null")) {
			return "", errors.New("null capture field")
		}
	}
	if tok, err = dec.Token(); err != nil || tok != json.Delim('}') {
		return "", errors.New("invalid capture object")
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return "", errors.New("trailing capture JSON")
	}
	if err = json.Unmarshal(body, dst); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(body)), nil
}

// normalizedCapture removes only the server-generated creation timestamp.
// The remaining canonical note bytes must match exactly, including body,
// project, title, tags and external ID. No legacy path is admitted.
func normalizedCapture(data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte("---\n")) {
		return nil, capturekey.ErrConflict
	}
	end := bytes.Index(data[4:], []byte("\n---\n"))
	if end < 0 {
		return nil, capturekey.ErrConflict
	}
	end += 4
	lines := bytes.Split(data[:end], []byte("\n"))
	count := 0
	for i, line := range lines {
		if bytes.HasPrefix(line, []byte("created: ")) {
			if _, err := time.Parse(time.RFC3339, string(line[len("created: "):])); err != nil {
				return nil, capturekey.ErrConflict
			}
			lines[i] = []byte("created: <server-generated>")
			count++
		}
	}
	if count != 1 {
		return nil, capturekey.ErrConflict
	}
	result := bytes.Join(lines, []byte("\n"))
	return append(result, data[end:]...), nil
}

// verifyCapturePayload reads the actual winning file after exclusive
// publication. Like capturekey.Publish, this assumes no hostile local
// filesystem actor swaps directory components during the operation.
func verifyCapturePayload(root, key string, result capturekey.Result, expected []byte) error {
	if result.Path != capturekey.CanonicalPath(key) {
		return capturekey.ErrConflict
	}
	path := filepath.Join(root, filepath.FromSlash(result.Path))
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return capturekey.ErrConflict
	}
	f, err := os.Open(path)
	if err != nil {
		return capturekey.ErrConflict
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(expected)+128)))
	if err != nil || len(data) >= len(expected)+128 {
		return capturekey.ErrConflict
	}
	got, err := normalizedCapture(data)
	if err != nil {
		return err
	}
	want, err := normalizedCapture(expected)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return capturekey.ErrConflict
	}
	return nil
}

func integrityMode(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-AgentVault-Receipt"))
}
