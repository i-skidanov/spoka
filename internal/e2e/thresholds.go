package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const thresholdsFile = "eval/thresholds.json"

// Thresholds are the owner-set pass limits for the DeepFilterNet3 end-to-end run.
type Thresholds struct {
	MinOutputRMSdBFS    float64
	MaxDelayMs          float64
	MinPauseNoiseDropDB float64
}

// LoadThresholds reads deepfilternet3's E2E limits from eval/thresholds.json under root.
func LoadThresholds(root string) (Thresholds, error) {
	f, err := os.Open(filepath.Join(root, thresholdsFile))
	if err != nil {
		return Thresholds{}, errors.New(thresholdsFile + " not found — the owner sets the DeepFilterNet3 E2E thresholds first")
	}
	defer f.Close()
	var doc struct {
		Model map[string]any `json:"deepfilternet3"`
	}
	if err := json.NewDecoder(f).Decode(&doc); err != nil {
		return Thresholds{}, fmt.Errorf("%s: %w", thresholdsFile, err)
	}
	var t Thresholds
	for _, k := range []struct {
		key string
		dst *float64
	}{
		{"e2e_min_output_rms_dbfs", &t.MinOutputRMSdBFS},
		{"e2e_max_delay_ms", &t.MaxDelayMs},
		{"e2e_min_pause_noise_drop_db", &t.MinPauseNoiseDropDB},
	} {
		v, ok := doc.Model[k.key]
		if !ok {
			return Thresholds{}, fmt.Errorf("%s has no deepfilternet3.%s", thresholdsFile, k.key)
		}
		n, ok := v.(float64)
		if !ok {
			return Thresholds{}, fmt.Errorf("%s: deepfilternet3.%s is not a number", thresholdsFile, k.key)
		}
		*k.dst = n
	}
	return t, nil
}
