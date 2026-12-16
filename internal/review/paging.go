package review

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nusapuksic/story/internal/retrieval"
)

const (
	DefaultPageRecords = 50
	DefaultPageBytes   = 96 * 1024
	MaxPageRecords     = 1000
	MaxPageBytes       = 32 * 1024 * 1024
)

type PageOptions struct {
	Cursor     string
	MaxRecords int
	MaxBytes   int
}

type Summary struct {
	Target    string `json:"target"`
	Type      string `json:"type"`
	ChapterID string `json:"chapter_id,omitempty"`
	BaseHash  string `json:"base_hash"`
	Revision  string `json:"revision,omitempty"`
	Status    string `json:"status"`
	Stale     bool   `json:"stale"`
	Inactive  bool   `json:"inactive,omitempty"`
}

type Page struct {
	Items          []Summary `json:"items"`
	NextCursor     string    `json:"next_cursor,omitempty"`
	TotalRecords   int       `json:"total_records"`
	ReturnedBytes  int       `json:"returned_bytes"`
	MaxRecords     int       `json:"max_records"`
	MaxBytes       int       `json:"max_bytes"`
	Complete       bool      `json:"complete"`
	ByteAccounting string    `json:"byte_accounting"`
}

type reviewCursor struct {
	Version   int    `json:"v"`
	Signature string `json:"signature"`
	Offset    int    `json:"offset"`
}

// ListPage returns bounded review summaries. Its cursor is bound to the exact
// ordered review view, which includes source state, decisions and candidates.
func (s *Service) ListPage(opts PageOptions) (Page, error) {
	items, err := s.List()
	if err != nil {
		return Page{}, err
	}
	summaries, signature, err := reviewSummaries(items)
	if err != nil {
		return Page{}, err
	}
	result, err := page(summaries, signature, opts)
	if err != nil {
		return Page{}, err
	}
	latestItems, err := s.List()
	if err != nil {
		return Page{}, err
	}
	_, latestSignature, err := reviewSummaries(latestItems)
	if err != nil {
		return Page{}, err
	}
	if latestSignature != signature {
		return Page{}, retrieval.ErrStaleCursor
	}
	return result, nil
}

func reviewSummaries(items []Item) ([]Summary, string, error) {
	summaries := make([]Summary, 0, len(items))
	for _, item := range items {
		summaries = append(summaries, Summary{Target: item.Target, Type: item.Type, ChapterID: item.ChapterID,
			BaseHash: item.BaseHash, Revision: item.Revision, Status: item.Status, Stale: item.Stale, Inactive: item.Inactive})
	}
	signatureData, err := json.Marshal(summaries)
	if err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256(signatureData)
	return summaries, "sha256:" + hex.EncodeToString(hash[:]), nil
}

func page(items []Summary, signature string, opts PageOptions) (Page, error) {
	if opts.MaxRecords == 0 {
		opts.MaxRecords = DefaultPageRecords
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultPageBytes
	}
	if opts.MaxRecords < 1 || opts.MaxRecords > MaxPageRecords || opts.MaxBytes < 1 || opts.MaxBytes > MaxPageBytes {
		return Page{}, errors.New("review page limits are outside their supported bounds")
	}
	cursor := reviewCursor{Version: 1, Signature: signature}
	if opts.Cursor != "" {
		if len(opts.Cursor) > 8192 {
			return Page{}, retrieval.ErrInvalidCursor
		}
		data, err := base64.RawURLEncoding.DecodeString(opts.Cursor)
		var parsed reviewCursor
		if err != nil || json.Unmarshal(data, &parsed) != nil || parsed.Version != 1 || parsed.Offset < 0 {
			return Page{}, retrieval.ErrInvalidCursor
		}
		if parsed.Signature != signature {
			return Page{}, retrieval.ErrStaleCursor
		}
		cursor = parsed
	}
	if cursor.Offset > len(items) {
		return Page{}, retrieval.ErrInvalidCursor
	}
	result := Page{Items: []Summary{}, TotalRecords: len(items), MaxRecords: opts.MaxRecords, MaxBytes: opts.MaxBytes,
		ByteAccounting: "sum_of_utf8_json_record_bytes_excluding_envelope"}
	next := cursor.Offset
	for ; next < len(items); next++ {
		encoded, err := json.Marshal(items[next])
		if err != nil {
			return Page{}, err
		}
		if len(result.Items) == opts.MaxRecords || result.ReturnedBytes+len(encoded) > opts.MaxBytes {
			if len(result.Items) == 0 {
				return Page{}, fmt.Errorf("review summary requires %d bytes; increase max_bytes (maximum %d)", len(encoded), MaxPageBytes)
			}
			break
		}
		result.Items = append(result.Items, items[next])
		result.ReturnedBytes += len(encoded)
	}
	cursor.Offset = next
	result.Complete = next == len(items)
	if !result.Complete {
		data, err := json.Marshal(cursor)
		if err != nil {
			return Page{}, err
		}
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return result, nil
}
