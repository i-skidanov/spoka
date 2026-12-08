package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

const validKeys = `"e2e_min_output_rms_dbfs": -50.5, "e2e_max_delay_ms": 40.25, "e2e_min_pause_noise_drop_db": 9.75`

func TestLoadThresholds_MissingFileKeyOrNumber_FailsExactlyAndExtraKeysLoad(t *testing.T) {
	cases := []struct {
		name    string
		content *string // nil: no eval/thresholds.json at all
		want    Thresholds
		wantErr string
	}{
		{name: "missing file", wantErr: "eval/thresholds.json not found — the owner sets the DeepFilterNet3 E2E thresholds first"},
		{name: "no min rms", content: ptr(`{"deepfilternet3": {"e2e_max_delay_ms": 40, "e2e_min_pause_noise_drop_db": 10}}`),
			wantErr: "eval/thresholds.json has no deepfilternet3.e2e_min_output_rms_dbfs"},
		{name: "no max delay", content: ptr(`{"deepfilternet3": {"e2e_min_output_rms_dbfs": -50, "e2e_min_pause_noise_drop_db": 10}}`),
			wantErr: "eval/thresholds.json has no deepfilternet3.e2e_max_delay_ms"},
		{name: "no pause drop", content: ptr(`{"deepfilternet3": {"e2e_min_output_rms_dbfs": -50, "e2e_max_delay_ms": 40}}`),
			wantErr: "eval/thresholds.json has no deepfilternet3.e2e_min_pause_noise_drop_db"},
		{name: "delay is a string", content: ptr(`{"deepfilternet3": {"e2e_min_output_rms_dbfs": -50, "e2e_max_delay_ms": "40", "e2e_min_pause_noise_drop_db": 10}}`),
			wantErr: "eval/thresholds.json: deepfilternet3.e2e_max_delay_ms is not a number"},
		{name: "truncated json", content: ptr(`{`), wantErr: "eval/thresholds.json: unexpected EOF"},
		{name: "extra keys", content: ptr(`{"note": "x", "other_model": {"e2e_max_delay_ms": 1}, "deepfilternet3": {` + validKeys + `, "pesq_min": 2.5}}`),
			want: Thresholds{MinOutputRMSdBFS: -50.5, MaxDelayMs: 40.25, MinPauseNoiseDropDB: 9.75}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if c.content != nil {
				if err := os.MkdirAll(filepath.Join(root, "eval"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "eval", "thresholds.json"), []byte(*c.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got, err := LoadThresholds(root)

			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != c.wantErr {
				t.Fatalf("error = %q, want %q", gotErr, c.wantErr)
			}
			if c.wantErr == "" && got != c.want {
				t.Fatalf("thresholds = %+v, want %+v", got, c.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }
