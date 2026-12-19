package draft

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	experimentsDir = "experiments" // under outputs.out_dir
	dirMode        = 0o750
	fileMode       = 0o600
)

// Dir is where drafts are written for an outputs.out_dir.
func Dir(outDir string) string { return filepath.Join(outDir, experimentsDir) }

// Write puts a draft and its ExperimentRequest under Dir(outDir) and records an
// experiment.drafted audit event. The files exist only if the event was
// recorded: when a file cannot be written or the audit fails, everything this
// call wrote is removed again, so no unaudited draft stays on disk. It returns
// the path of the rendered draft. Nothing is executed.
func Write(sink audit.Sink, actor string, now time.Time, outDir string, d contracts.ExperimentDraft) (string, error) {
	dir := Dir(outDir)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	req := d.Request
	reqJSON, _ := json.MarshalIndent(req, "", "  ") // plain data cannot fail to marshal
	draftPath := filepath.Join(dir, d.Filename)
	requestPath := filepath.Join(dir, req.FindingID+"-"+strings.ReplaceAll(req.Action, ".", "-")+".request.json")

	var written []string
	undo := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
	}
	for _, w := range []struct{ path, content string }{{draftPath, d.Rendered}, {requestPath, string(reqJSON) + "\n"}} {
		if err := os.WriteFile(w.path, []byte(w.content), fileMode); err != nil {
			undo()
			return "", fmt.Errorf("writing %s: %w", w.path, err)
		}
		written = append(written, w.path)
	}
	ev, _ := contracts.NewAuditEvent(now, "experiment.drafted", actor, map[string]any{
		"finding_id": req.FindingID, "request_id": req.ID, "action": req.Action, "engine": string(req.Engine), "file": d.Filename,
	})
	if err := sink.Audit(ev); err != nil {
		undo()
		return "", err
	}
	return draftPath, nil
}
