package e2e

import (
	"fmt"
	"math"
)

const samplesPerMs = 48 // the filter runs at 48 kHz

// Measured is what one end-to-end run observed.
type Measured struct {
	OutputRMSdBFS    float64
	DelaySamples     int
	PauseNoiseDropDB float64
}

// RMSdBFS is the level of samples in dB relative to full scale.
func RMSdBFS(x []float64) float64 {
	if len(x) == 0 {
		return math.Inf(-1) // no signal: 0/0 would be NaN, which no threshold comparison catches
	}
	var s float64
	for _, v := range x {
		s += v * v
	}
	return 10 * math.Log10(s/float64(len(x)))
}

// Check lists every threshold m misses, in threshold order; nil means the run passed.
func Check(t Thresholds, m Measured) []string {
	var fails []string
	if m.OutputRMSdBFS < t.MinOutputRMSdBFS {
		fails = append(fails, fmt.Sprintf("output level %.1f dBFS is below deepfilternet3.e2e_min_output_rms_dbfs %.1f", m.OutputRMSdBFS, t.MinOutputRMSdBFS))
	}
	if m.DelaySamples < 0 {
		fails = append(fails, fmt.Sprintf("delay %d samples is negative — the recording is not aligned to the clip", m.DelaySamples))
	} else if float64(m.DelaySamples) > t.MaxDelayMs*samplesPerMs {
		fails = append(fails, fmt.Sprintf("delay %d samples (%.1f ms) is above deepfilternet3.e2e_max_delay_ms %.1f", m.DelaySamples, float64(m.DelaySamples)/samplesPerMs, t.MaxDelayMs))
	}
	if m.PauseNoiseDropDB < t.MinPauseNoiseDropDB {
		fails = append(fails, fmt.Sprintf("noise in pauses dropped %.1f dB, below deepfilternet3.e2e_min_pause_noise_drop_db %.1f", m.PauseNoiseDropDB, t.MinPauseNoiseDropDB))
	}
	return fails
}
