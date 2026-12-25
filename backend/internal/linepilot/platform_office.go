package linepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func (p *Platform) officeScript() string {
	if v := os.Getenv("LINE_PILOT_OFFICE_SCRIPT"); v != "" {
		return v
	}
	return filepath.Join(filepath.Dir(p.Solver.Script), "office_read.py")
}

type officeResponse struct {
	Sheets []spreadsheetSheet `json:"sheets"`
	Text   string             `json:"text"`
	Error  string             `json:"error"`
}

func (p *Platform) runOffice(ctx context.Context, kind string, raw []byte) (*officeResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Solver.Python, p.officeScript(), kind)
	cmd.Stdin = bytes.NewReader(raw)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("office reader failed: %v %s", err, truncateString(errb.String(), 200))
	}
	resp := &officeResponse{}
	if err := json.Unmarshal(out.Bytes(), resp); err != nil {
		return nil, fmt.Errorf("office reader response invalid: %v", err)
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("%s", resp.Error)
	}
	return resp, nil
}
func (p *Platform) readOffice(ctx context.Context, kind string, raw []byte) ([]spreadsheetSheet, error) {
	r, err := p.runOffice(ctx, kind, raw)
	if err != nil {
		return nil, err
	}
	if len(r.Sheets) == 0 {
		return nil, fmt.Errorf("XLSX 没有工作表")
	}
	return r.Sheets, nil
}
func (p *Platform) readOfficeText(ctx context.Context, kind string, raw []byte) (string, error) {
	r, err := p.runOffice(ctx, kind, raw)
	if err != nil {
		return "", err
	}
	return r.Text, nil
}
func truncateString(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
