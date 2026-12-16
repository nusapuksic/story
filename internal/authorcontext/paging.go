package authorcontext

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	DefaultPageRecords = 50
	DefaultPageBytes   = 96 * 1024
	MaxPageRecords     = 1000
	MaxPageBytes       = 32 * 1024 * 1024
)

var (
	ErrInvalidCursor = errors.New("invalid_cursor")
	ErrStaleCursor   = errors.New("stale_cursor")
)

type PageOptions struct {
	Cursor     string
	MaxRecords int
	MaxBytes   int
}

type Page struct {
	Entries        []Entry `json:"entries"`
	NextCursor     string  `json:"next_cursor,omitempty"`
	TotalRecords   int     `json:"total_records"`
	ReturnedBytes  int     `json:"returned_bytes"`
	MaxRecords     int     `json:"max_records"`
	MaxBytes       int     `json:"max_bytes"`
	Complete       bool    `json:"complete"`
	ByteAccounting string  `json:"byte_accounting"`
}

type pageCursor struct {
	Version   int    `json:"v"`
	Request   string `json:"request"`
	Signature string `json:"signature"`
	Offset    int    `json:"offset"`
}

// ListPage returns current author declarations in deterministic creation order.
// Its cursor becomes stale whenever the author journal changes.
func ListPage(projectDir string, opts PageOptions) (Page, error) {
	entries, raw, err := load(projectDir)
	if err != nil {
		return Page{}, err
	}
	current := latest(entries)
	ordered := make([]Entry, 0, len(current))
	for _, event := range entries {
		if event.Action == "create" {
			ordered = append(ordered, current[event.ID])
		}
	}
	return page(projectDir, "list", ordered, journalSignature(raw), opts)
}

// HistoryPage returns oldest-first immutable revisions for one declaration.
// Its cursor is bound to the entry ID and current author journal signature.
func HistoryPage(projectDir, id string, opts PageOptions) (Page, error) {
	entries, raw, err := load(projectDir)
	if err != nil {
		return Page{}, err
	}
	ordered := make([]Entry, 0)
	for _, entry := range entries {
		if entry.ID == id {
			ordered = append(ordered, entry)
		}
	}
	if len(ordered) == 0 {
		return Page{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return page(projectDir, "history:"+id, ordered, journalSignature(raw), opts)
}

func page(projectDir, request string, entries []Entry, signature string, opts PageOptions) (Page, error) {
	if opts.MaxRecords == 0 {
		opts.MaxRecords = DefaultPageRecords
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultPageBytes
	}
	if opts.MaxRecords < 1 || opts.MaxRecords > MaxPageRecords || opts.MaxBytes < 1 || opts.MaxBytes > MaxPageBytes {
		return Page{}, errors.New("author context page limits are outside their supported bounds")
	}
	cursor := pageCursor{Version: 1, Request: request, Signature: signature}
	if opts.Cursor != "" {
		if len(opts.Cursor) > 8192 {
			return Page{}, ErrInvalidCursor
		}
		data, err := base64.RawURLEncoding.DecodeString(opts.Cursor)
		var parsed pageCursor
		if err != nil || json.Unmarshal(data, &parsed) != nil || parsed.Version != 1 || parsed.Request != request || parsed.Offset < 0 {
			return Page{}, ErrInvalidCursor
		}
		if parsed.Signature != signature {
			return Page{}, ErrStaleCursor
		}
		cursor = parsed
	}
	if cursor.Offset > len(entries) {
		return Page{}, ErrInvalidCursor
	}
	result := Page{Entries: []Entry{}, TotalRecords: len(entries), MaxRecords: opts.MaxRecords, MaxBytes: opts.MaxBytes,
		ByteAccounting: "sum_of_utf8_json_record_bytes_excluding_envelope"}
	next := cursor.Offset
	for ; next < len(entries); next++ {
		encoded, err := json.Marshal(entries[next])
		if err != nil {
			return Page{}, err
		}
		if len(result.Entries) == opts.MaxRecords || result.ReturnedBytes+len(encoded) > opts.MaxBytes {
			if len(result.Entries) == 0 {
				return Page{}, fmt.Errorf("author context entry requires %d bytes; increase max_bytes (maximum %d)", len(encoded), MaxPageBytes)
			}
			break
		}
		result.Entries = append(result.Entries, entries[next])
		result.ReturnedBytes += len(encoded)
	}
	cursor.Offset = next
	result.Complete = next == len(entries)
	if !result.Complete {
		data, err := json.Marshal(cursor)
		if err != nil {
			return Page{}, err
		}
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	currentSignature, err := Signature(projectDir)
	if err != nil {
		return Page{}, err
	}
	if currentSignature != signature {
		return Page{}, ErrStaleCursor
	}
	return result, nil
}

func journalSignature(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
