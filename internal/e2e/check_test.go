package e2e

import (
	"math"
	"slices"
	"testing"
)

func TestCheck_ThresholdBoundariesSilenceAndNegativeLag_ReportExactFailuresInOrder(t *testing.T) {
	fixture := Thresholds{MinOutputRMSdBFS: -50.0, MaxDelayMs: 40.0, MinPauseNoiseDropDB: 10.0}
	const (
		lowRMS      = "output level -50.1 dBFS is below deepfilternet3.e2e_min_output_rms_dbfs -50.0"
		longLag     = "delay 1921 samples (40.0 ms) is above deepfilternet3.e2e_max_delay_ms 40.0"
		weakDrop    = "noise in pauses dropped 9.9 dB, below deepfilternet3.e2e_min_pause_noise_drop_db 10.0"
		silentLevel = "output level -Inf dBFS is below deepfilternet3.e2e_min_output_rms_dbfs -50.0"
	)
	cases := []struct {
		name string
		m    Measured
		want []string
	}{
		{name: "all met", m: Measured{OutputRMSdBFS: -30, DelaySamples: 960, PauseNoiseDropDB: 20}},
		{name: "level equal", m: Measured{OutputRMSdBFS: -50.0, DelaySamples: 960, PauseNoiseDropDB: 20}},
		{name: "level just below", m: Measured{OutputRMSdBFS: -50.1, DelaySamples: 960, PauseNoiseDropDB: 20}, want: []string{lowRMS}},
		{name: "delay equal 1920 samples", m: Measured{OutputRMSdBFS: -30, DelaySamples: 1920, PauseNoiseDropDB: 20}},
		{name: "delay 1921 samples", m: Measured{OutputRMSdBFS: -30, DelaySamples: 1921, PauseNoiseDropDB: 20}, want: []string{longLag}},
		{name: "drop equal", m: Measured{OutputRMSdBFS: -30, DelaySamples: 960, PauseNoiseDropDB: 10.0}},
		{name: "drop just below", m: Measured{OutputRMSdBFS: -30, DelaySamples: 960, PauseNoiseDropDB: 9.9}, want: []string{weakDrop}},
		{name: "all three miss", m: Measured{OutputRMSdBFS: -50.1, DelaySamples: 1921, PauseNoiseDropDB: 9.9}, want: []string{lowRMS, longLag, weakDrop}},
		{name: "silent recording", m: Measured{OutputRMSdBFS: RMSdBFS(make([]float64, 4800)), DelaySamples: 960, PauseNoiseDropDB: 20},
			want: []string{silentLevel}},
		{name: "empty recording", m: Measured{OutputRMSdBFS: RMSdBFS(nil), DelaySamples: 960, PauseNoiseDropDB: 20},
			want: []string{silentLevel}},
		{name: "negative lag", m: Measured{OutputRMSdBFS: -30, DelaySamples: -5, PauseNoiseDropDB: 20},
			want: []string{"delay -5 samples is negative — the recording is not aligned to the clip"}},
		{name: "zero lag", m: Measured{OutputRMSdBFS: -30, DelaySamples: 0, PauseNoiseDropDB: 20}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Check(fixture, c.m)

			if !slices.Equal(got, c.want) {
				t.Errorf("Check(%+v) = %q, want %q", c.m, got, c.want)
			}
		})
	}
}

func TestRMSdBFS_ConstantAndSquareSignals_EqualTwentyLog10OfAmplitude(t *testing.T) {
	const n = 480 // more than one sample, so a sum that is not divided by the count shows
	cases := []struct {
		name      string
		amplitude float64
		x         []float64
	}{
		{name: "constant full scale is 0 dBFS", amplitude: 1.0, x: constant(n, 1.0)},
		{name: "constant half scale", amplitude: 0.5, x: constant(n, 0.5)},
		{name: "square wave of amplitude 0.25", amplitude: 0.25, x: square(n, 0.25)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := 20 * math.Log10(c.amplitude) // the RMS of a constant or a ±a square wave is a

			got := RMSdBFS(c.x)

			if math.Abs(got-want) > 1e-9 {
				t.Errorf("RMSdBFS(%s) = %.12f, want %.12f", c.name, got, want)
			}
		})
	}
}

func constant(n int, v float64) []float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = v
	}
	return x
}

// square alternates +a and -a.
func square(n int, a float64) []float64 {
	x := constant(n, a)
	for i := 1; i < n; i += 2 {
		x[i] = -a
	}
	return x
}
