package candidate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

const recordKeys = "version id logical_key kind chapter_id parent_id run_id task_id task_signature source_signature context_signature selection_signature contract_version instruction_version payload_hash submission_key submission_hash created_at contract payload submission citations provenance"
const selectionKeys = "version id logical_key candidate_id base_hash previous_candidate_id parent_revision created_at note"

func loadRecords(projectDir string) ([]Record, []byte, error) {
	records := []Record{}
	data, err := readJournal(projectDir, Path, func(raw []byte) error {
		var record Record
		if err := decodeRecord(raw, recordKeys, &record); err != nil {
			return err
		}
		records = append(records, record)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if err := validateRecords(records); err != nil {
		return nil, nil, err
	}
	return records, data, nil
}

func loadSelections(projectDir string, records []Record) ([]Selection, []byte, error) {
	selections := []Selection{}
	data, err := readJournal(projectDir, SelectionsPath, func(raw []byte) error {
		var selection Selection
		if err := decodeRecord(raw, selectionKeys, &selection); err != nil {
			return err
		}
		selections = append(selections, selection)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if err := validateSelections(records, selections); err != nil {
		return nil, nil, err
	}
	return selections, data, nil
}

func decodeRecord(raw []byte, keys string, target any) error {
	value, err := decodeUniqueJSON(raw, MaxRecordBytes)
	if err != nil {
		return err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return errors.New("journal record must be an object")
	}
	allowed := map[string]bool{}
	for _, key := range strings.Fields(keys) {
		allowed[key] = true
	}
	for key := range object {
		if !allowed[key] {
			return fmt.Errorf("unsupported journal property %q", key)
		}
	}
	// Exact key checks also cover nested citation fields; encoding/json itself
	// otherwise accepts case-insensitive aliases for Go struct fields.
	if refs, ok := object["citations"].([]any); ok {
		for _, ref := range refs {
			object, ok := ref.(map[string]any)
			if !ok {
				return errors.New("citation must be an object")
			}
			for key := range object {
				if key != "paragraph_id" && key != "paragraph_revision_id" && key != "source_revision_id" {
					return fmt.Errorf("unsupported citation property %q", key)
				}
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func canonicalObject(raw []byte, maxBytes int) (json.RawMessage, error) {
	value, err := decodeUniqueJSON(raw, maxBytes)
	if err != nil {
		return nil, err
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, errors.New("JSON value must be an object")
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(canonical) > maxBytes {
		return nil, fmt.Errorf("canonical JSON exceeds %d bytes", maxBytes)
	}
	return canonical, nil
}

func decodeUniqueJSON(raw []byte, maxBytes int) (any, error) {
	if len(raw) == 0 || len(raw) > maxBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("JSON is empty, invalid UTF-8, or exceeds %d bytes", maxBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, err := readJSONValue(decoder, 0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("JSON must contain exactly one value")
	}
	return value, nil
}

func readJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("JSON nesting exceeds its depth limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, container := token.(json.Delim)
	if !container {
		return token, nil
	}
	switch delimiter {
	case '{':
		object := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("JSON object key is not a string")
			}
			if _, exists := object[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			child, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object[key] = child
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		array := []any{}
		for decoder.More() {
			child, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, child)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return array, nil
	default:
		return nil, errors.New("unexpected JSON delimiter")
	}
}

// checkedPath refuses symbolic links anywhere in canonical journal paths.
// Read-only calls never create their missing directory or file.
func checkedPath(projectDir, relative string, create bool) (string, error) {
	if _, err := pathpolicy.Resolve(projectDir, relative); err != nil {
		return "", err
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("candidate project root must be a directory without a symbolic link")
	}
	current := root
	parts := strings.Split(relative, "/")
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err = os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if create && index < len(parts)-1 {
				if err := os.Mkdir(current, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
					return "", err
				}
				info, err = os.Lstat(current)
			} else {
				continue
			}
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symbolic link in canonical candidate path")
		}
		if (index < len(parts)-1 && !info.IsDir()) || (index == len(parts)-1 && !info.Mode().IsRegular()) {
			return "", errors.New("invalid canonical candidate path type")
		}
	}
	return current, nil
}

func readJournal(projectDir, relative string, accept func([]byte) error) ([]byte, error) {
	path, err := checkedPath(projectDir, relative, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJournal, err)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), MaxRecordBytes+1)
	for line := 1; scanner.Scan(); line++ {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 || len(raw) > MaxRecordBytes {
			return nil, fmt.Errorf("%w: %s:%d: empty or oversized journal record", ErrInvalidJournal, path, line)
		}
		if err := accept(raw); err != nil {
			return nil, fmt.Errorf("%w: %s:%d: %v", ErrInvalidJournal, path, line, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalidJournal, path, err)
	}
	return data, nil
}

var renameJournal = os.Rename

func appendJournal(projectDir, relative string, previous []byte, record any) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(raw) > MaxRecordBytes {
		return fmt.Errorf("candidate journal record exceeds %d bytes", MaxRecordBytes)
	}
	path, err := checkedPath(projectDir, relative, true)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".candidate-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	write := func(data []byte) error { _, err := temporary.Write(data); return err }
	if err = write(previous); err == nil && len(previous) != 0 && previous[len(previous)-1] != '\n' {
		err = write([]byte{'\n'})
	}
	if err == nil {
		err = write(raw)
	}
	if err == nil {
		err = write([]byte{'\n'})
	}
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return renameJournal(temporary.Name(), path)
}
