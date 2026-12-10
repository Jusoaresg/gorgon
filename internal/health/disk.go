package health

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
)

type DiskUsage struct {
	Label       string  `json:"label"`
	Path        string  `json:"path"`
	TotalBytes  uint64  `json:"total_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	UsedPercent float64 `json:"used_percent"`
	Status      string  `json:"status"` // "healthy", "degraded", "unhealthy"
	Error       string  `json:"error,omitempty"`
}

func CheckDiskUsage(label, targetPath, baseDir string) DiskUsage {
	resolved := targetPath
	if resolved == "" {
		return DiskUsage{
			Label:  label,
			Path:   targetPath,
			Status: "unhealthy",
			Error:  "path not configured",
		}
	}
	if !filepath.IsAbs(resolved) && baseDir != "" {
		resolved = filepath.Join(baseDir, resolved)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return DiskUsage{
			Label:  label,
			Path:   resolved,
			Status: "unhealthy",
			Error:  fmt.Sprintf("path inaccessible: %v", err),
		}
	}

	total, free, err := diskSpace(resolved, info.IsDir())
	if err != nil {
		return DiskUsage{
			Label:  label,
			Path:   resolved,
			Status: "unhealthy",
			Error:  err.Error(),
		}
	}

	var used uint64
	if total >= free {
		used = total - free
	}

	var pct float64
	if total > 0 {
		pct = math.Round((float64(used)/float64(total))*1000) / 10
	}

	status := "healthy"
	if pct >= 95.0 {
		status = "unhealthy"
	} else if pct >= 85.0 {
		status = "degraded"
	}

	return DiskUsage{
		Label:       label,
		Path:        resolved,
		TotalBytes:  total,
		UsedBytes:   used,
		FreeBytes:   free,
		UsedPercent: pct,
		Status:      status,
	}
}
