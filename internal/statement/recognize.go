package statement

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed vision.js
var visionScript string

// Recognize reads a single statement using the system OCR. It keeps the OCR
// output in memory and returns only the commission rate and its source amounts.
func Recognize(ctx context.Context, path string) (Estimate, error) {
	kind := strings.ToLower(filepath.Ext(path))
	switch kind {
	case ".pdf", ".png", ".jpg", ".jpeg":
	default:
		return Estimate{}, errors.New("请选择 PDF、PNG 或 JPG 交割单")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", visionScript, "--", kind, path).Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Estimate{}, errors.New("识别交割单超时，请更换文件或手动填写")
		}
		if ctx.Err() != nil {
			return Estimate{}, ctx.Err()
		}
		return Estimate{}, errors.New("无法识别交割单，请选择可打开的 PDF 或清晰截图，也可以手动填写")
	}
	var pages [][]word
	if err := json.Unmarshal(data, &pages); err != nil {
		return Estimate{}, errors.New("无法读取识别结果，请更换交割单或手动填写")
	}
	return estimateRate(pages)
}
