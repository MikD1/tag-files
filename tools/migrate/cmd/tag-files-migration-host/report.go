package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	migrate "github.com/mikd1/tag-files/app/tools/migrate"
)

func failedReport(o options) error {
	s, err := loadOperation(o.State)
	if err != nil {
		return err
	}
	b, err := regular(filepath.Join(o.State, "journal", "automatic-result.json"), 128<<20)
	if err != nil {
		return err
	}
	return renderReport(o, s, b, false)
}

// The text is a view of the JSON covered by verified.json. A completed rerun
// regenerates it from the checked bytes, even if report.txt was lost or edited.
func renderReport(o options, s operation, b []byte, complete bool) error {
	var result struct {
		Complete bool
		Counts   *migrate.CountReport
	}
	if err := json.Unmarshal(b, &result); err != nil {
		return err
	}
	if result.Complete != complete || result.Counts == nil || len(result.Counts.Rows) == 0 {
		return errors.New("expected migration verification counts and matching completion status")
	}
	if complete {
		for _, row := range result.Counts.Rows {
			if row.Status != "OK" {
				return fmt.Errorf("migration count %s: %s", row.Status, row.Name)
			}
		}
	}
	var table bytes.Buffer
	if !complete {
		table.WriteString("Verification incomplete\n")
	}
	if err := result.Counts.WriteText(&table, filepath.Join(s.TargetDirectory+".migration", "not-migrated.jsonl")); err != nil {
		return err
	}
	return atomicFile(filepath.Join(o.State, "report.txt"), table.Bytes(), 0600)
}

// The host inspects native storage after the copy tool exits. Add the warning
// before sealing the result, keeping the full per-entry list in storage-changes.json.
func recordStorageChanges(path string, b []byte, changed int) ([]byte, error) {
	if changed == 0 {
		return b, nil
	}
	if changed < 0 {
		return nil, errors.New("invalid number of storage changes")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(b, &payload); err != nil {
		return nil, err
	}
	var counts migrate.CountReport
	if err := json.Unmarshal(payload["counts"], &counts); err != nil {
		return nil, err
	}
	warning := fmt.Sprintf("%d old storage entries changed outside %s. See storage-changes.json.", changed, minioService)
	counts.Warnings = append(counts.Warnings, warning)
	var err error
	payload["counts"], err = json.Marshal(counts)
	if err != nil {
		return nil, err
	}
	b, err = json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	return b, atomicFile(path, b, 0600)
}
