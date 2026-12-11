// Package audit writes one JSON line per decision. Each line carries the
// sha256 of the line before it, so an edited or removed line breaks the
// chain and Verify reports where.
package audit

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// Record is one audit line.
type Record struct {
	Time     time.Time `json:"time"`
	Version  string    `json:"hinge_version"`
	DryRun   bool      `json:"dry_run"`
	Change   any       `json:"change"`   // the facts the decision was made from
	Decision any       `json:"decision"` // tier, reasons, checklist, policy hash, head commit
	Prev     string    `json:"prev"`     // sha256 of the previous line, "" for the first
}

func lastLine(path string) ([]byte, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var last []byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			last = append(last[:0], sc.Bytes()...)
		}
	}
	return last, sc.Err()
}

func sum(line []byte) string {
	h := sha256.Sum256(line)
	return hex.EncodeToString(h[:])
}

// Append adds a record to the log at path, linking it to the last line.
func Append(path string, r Record) error {
	last, err := lastLine(path)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if last != nil {
		r.Prev = sum(last)
	}
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return fmt.Errorf("audit: %w", err)
	}
	return f.Close()
}

// Verify checks the chain and returns the number of records.
func Verify(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("audit: %w", err)
	}
	prev, n := "", 0
	for _, line := range bytes.Split(b, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		n++
		var r Record
		if err := json.Unmarshal(line, &r); err != nil {
			return n, fmt.Errorf("audit: record %d: %w", n, err)
		}
		if r.Prev != prev {
			return n, fmt.Errorf("audit: record %d does not link to the record before it: the log was edited", n)
		}
		prev = sum(line)
	}
	return n, nil
}
