//go:build integration

package e2e_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/e2e"
	"github.com/i-skidanov/spoka/internal/pwtest"
)

const (
	rate      = 48000
	testSink  = "spoka_test_sink"
	cleanWAV  = "../../testdata/e2e/p232_005.wav" // small fixtures committed in git (see testdata/e2e/SOURCES.md)
	noiseWAV  = "../../testdata/e2e/straffic_10s.wav"
	leadPause = 2 * rate        // noise only before the speech
	tailPause = 3 * rate / 2    // noise only after the speech
	snrDB     = 5.0             // speech to noise over the speech span
	padding   = rate / 2        // silence played after the clip so the delayed output is recorded too
	recNode   = "spoka_e2e_rec" // the two-channel recorder: FL = test mic (input), FR = spoka (output)
)

// readWAV returns the samples of a 16-bit PCM mono WAV file scaled to [-1, 1).
func readWAV(t *testing.T, path string) []float64 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v", err)
	}
	for i := 12; i+8 <= len(b); {
		id, n := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:]))
		if id == "data" {
			pcm := b[i+8 : min(i+8+n, len(b))]
			x := make([]float64, len(pcm)/2)
			for k := range x {
				x[k] = float64(int16(binary.LittleEndian.Uint16(pcm[2*k:]))) / 32768
			}
			return x
		}
		i += 8 + n + n%2
	}
	t.Fatalf("%s has no data chunk", path)
	return nil
}

func rms(x []float64) float64 {
	var s float64
	for _, v := range x {
		s += v * v
	}
	return math.Sqrt(s / float64(len(x)))
}

// bestLag returns the d in [lo, hi] that maximises the sum of ref[i]*x[base+i+d].
func bestLag(ref, x []float64, base, lo, hi int) int {
	best, bestSum := lo, math.Inf(-1)
	for d := lo; d <= hi; d++ {
		var s float64
		for i, r := range ref {
			if j := base + i + d; j >= 0 && j < len(x) {
				s += r * x[j]
			}
		}
		if s > bestSum {
			best, bestSum = d, s
		}
	}
	return best
}

// running reports whether a process in /proc has exactly the argv argv.
func running(argv ...string) bool {
	want := strings.Join(argv, "\x00") + "\x00"
	files, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && string(b) == want {
			return true
		}
	}
	return false
}

// hasPort reports whether pw-link lists the port node:port.
func hasPort(t *testing.T, port string) bool {
	t.Helper()
	out, err := exec.Command("pw-link", "-io").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if l == port {
			return true
		}
	}
	return false
}

// within polls cond every 100 ms and reports whether it held before d ran out.
func within(d time.Duration, cond func() bool) bool {
	deadline := time.After(d)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			return cond()
		case <-tick.C:
		}
	}
	return true
}

// start runs cmd and kills and reaps it when the test ends, in case the test stopped early.
func start(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", cmd.Args[0], err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
}

// waitExit waits up to d for cmd to exit after sig and reports the error of Wait.
func waitExit(t *testing.T, cmd *exec.Cmd, sig syscall.Signal, d time.Duration) error {
	t.Helper()
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatalf("signal %s: %v", cmd.Args[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("%s did not exit within %s of %s", cmd.Args[0], d, sig)
		return nil
	}
}

// clip is the fixed noisy test clip and what the measurement needs to know about it.
type clip struct {
	clean, noisy []float64
	pauses       [][2]int // the labelled noise-only spans, in clip samples
}

// buildClip makes the fixed clip: lead pause, p232_005, tail pause, all over street noise at 5 dB SNR.
func buildClip(t *testing.T) clip {
	t.Helper()
	speech := readWAV(t, cleanWAV)
	noise := readWAV(t, noiseWAV) // already starts 10 s into STRAFFIC
	clean := make([]float64, leadPause+len(speech)+tailPause)
	copy(clean[leadPause:], speech)
	gain := rms(speech) / rms(noise[leadPause:leadPause+len(speech)]) / math.Pow(10, snrDB/20)
	noisy := make([]float64, len(clean))
	for i := range noisy {
		noisy[i] = clean[i] + gain*noise[i]
	}
	// 1 s before the speech (after 1 s for the filter to settle) and the tail.
	pauses := [][2]int{{rate, leadPause}, {leadPause + len(speech) + rate/4, len(clean)}}
	return clip{clean: clean, noisy: noisy, pauses: pauses}
}

// startTestMic starts the test sink that feeds the test mic, a non-virtual Audio/Source that spoka lists as a physical mic.
// Nodes of the same names left by a crashed or timed-out run are destroyed first, so a stale silent mic is never picked.
func startTestMic(t *testing.T) {
	t.Helper()
	for _, node := range []string{pwtest.TestMic, testSink} {
		if out, err := exec.Command("pw-cli", "destroy", node).CombinedOutput(); err != nil { // an unknown node is not an error
			t.Fatalf("pw-cli destroy %s: %v: %s", node, err, out)
		}
	}
	loop := exec.Command("pw-loopback", "-n", "spoka_test", "--channels", "1",
		"--capture-props", "media.class=Audio/Sink node.name="+testSink+" audio.position=[MONO]",
		"--playback-props", "media.class=Audio/Source node.name="+pwtest.TestMic+" audio.position=[MONO] node.virtual=false")
	start(t, loop)
	if !within(5*time.Second, func() bool { return hasPort(t, pwtest.TestMic+":capture_MONO") }) {
		t.Fatal("test mic did not appear within 5 s")
	}
}

// startServe builds spoka, saves settings as its config and starts spoka serve with its runtime folder under dir;
// serve runs the plugin of the installed model in the real data directory (pwtest.Plugin).
// It returns the command, its stderr and the filter config path that names its pipewire child.
func startServe(t *testing.T, dir string, settings config.Settings) (*exec.Cmd, *bytes.Buffer, string) {
	t.Helper()
	bin := filepath.Join(dir, "spoka")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/i-skidanov/spoka/cmd/spoka").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	cfgDir := filepath.Join(dir, "config", "spoka")
	cfg, _ := json.Marshal(settings)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(dir, "run")
	if err := os.Mkdir(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	serve := exec.Command(bin, "serve")
	serve.Env = append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_RUNTIME_DIR="+runtime,
		"PIPEWIRE_RUNTIME_DIR="+os.Getenv("XDG_RUNTIME_DIR"))
	var serveErr bytes.Buffer
	serve.Stderr = &serveErr
	start(t, serve)
	if !within(10*time.Second, func() bool { return hasPort(t, config.OwnNode+":capture_MONO") }) {
		t.Fatal("node spoka did not appear within 10 s")
	}
	return serve, &serveErr, filepath.Join(runtime, "spoka", "filter.conf")
}

// record plays noisy into the test sink while recording the test mic (FL) and spoka (FR), and returns the
// interleaved f32 recording once the recorder has stopped.
func record(t *testing.T, noisy []float64) []byte {
	t.Helper()
	var recorded bytes.Buffer
	rec := exec.Command("pw-record", "--target", "0", "--rate", "48000", "--channels", "2", "--channel-map", "FL,FR",
		"--format", "f32", "-P", "{ node.name = "+recNode+" }", "-")
	rec.Stdout = &recorded
	start(t, rec)
	if !within(5*time.Second, func() bool { return hasPort(t, recNode+":input_FR") }) {
		t.Fatal("recorder did not appear within 5 s")
	}
	for _, link := range [][2]string{{pwtest.TestMic + ":capture_MONO", recNode + ":input_FL"}, {config.OwnNode + ":capture_MONO", recNode + ":input_FR"}} {
		if out, err := exec.Command("pw-link", link[0], link[1]).CombinedOutput(); err != nil {
			t.Fatalf("pw-link %s %s: %v: %s", link[0], link[1], err, out)
		}
	}

	pcm := make([]byte, 4*(len(noisy)+padding))
	for i, v := range noisy {
		binary.LittleEndian.PutUint32(pcm[4*i:], math.Float32bits(float32(v)))
	}
	play := exec.Command("pw-play", "--target", testSink, "--rate", "48000", "--channels", "1", "--format", "f32", "-")
	play.Stdin = bytes.NewReader(pcm)
	start(t, play)
	done := make(chan error, 1)
	go func() { done <- play.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("pw-play: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("pw-play did not finish the clip within 30 s")
	}
	_ = waitExit(t, rec, syscall.SIGINT, 5*time.Second)
	return recorded.Bytes()
}

// channels splits an interleaved two-channel f32 recording into the test mic (FL) and spoka (FR) channels.
func channels(recorded []byte) (in, out []float64) {
	frames := len(recorded) / 8
	in, out = make([]float64, frames), make([]float64, frames)
	for i := range frames {
		in[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(recorded[8*i:])))
		out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(recorded[8*i+4:])))
	}
	return in, out
}

const (
	onsetFrame  = rate / 100 // 10 ms frames for onset detection
	onsetDropDB = 20.0       // a frame counts as clip once its RMS is within this of the clip's first 100 ms
	onsetFrames = 5          // consecutive loud frames needed, so a lone click or dither burst is not the onset
)

// clipOnset returns where the clip starts in the input channel: the first run of onsetFrames frames whose RMS
// stays within onsetDropDB of the clip's first 100 ms, refined against the noisy clip over ±10 ms.
func clipOnset(t *testing.T, c clip, in []float64) int {
	t.Helper()
	head := c.noisy[:rate/10]
	level := rms(head) * math.Pow(10, -onsetDropDB/20)
	run := 0
	for f := 0; (f+1)*onsetFrame <= len(in); f++ {
		if rms(in[f*onsetFrame:(f+1)*onsetFrame]) <= level {
			run = 0
			continue
		}
		if run++; run == onsetFrames {
			first := (f - onsetFrames + 1) * onsetFrame
			return first + bestLag(head, in, first, -onsetFrame, onsetFrame)
		}
	}
	t.Fatalf("input channel never stays above %.1f dBFS for %d frames of 10 ms: the clip is not recorded", e2e.RMSdBFS(head)-onsetDropDB, onsetFrames)
	return 0
}

// measure aligns the recorded channels to the clip and measures the output level, the delay and the noise drop in the pauses.
func measure(t *testing.T, c clip, in, out []float64) e2e.Measured {
	t.Helper()
	frames := len(in)
	onset := clipOnset(t, c, in)
	// The output is aligned to the clean reference over 0.5 s of speech.
	from := leadPause + rate/2
	delay := bestLag(c.clean[from:from+rate/2], out, onset+from, -rate/20, rate/2)
	shift := onset + delay
	if shift < 0 || shift+len(c.clean) > frames {
		t.Fatalf("aligned clip [%d, %d) is outside the %d recorded frames", shift, shift+len(c.clean), frames)
	}
	var noisyPauses, outPauses []float64
	for _, p := range c.pauses {
		if p[1] <= p[0] {
			// RMSdBFS of an empty slice is -Inf, and -Inf - -Inf is NaN, which passes every threshold comparison.
			t.Fatalf("pause [%d, %d) is empty: the pause-noise drop cannot be measured", p[0], p[1])
		}
		noisyPauses = append(noisyPauses, c.noisy[p[0]:p[1]]...)
		outPauses = append(outPauses, out[shift+p[0]:shift+p[1]]...)
	}
	return e2e.Measured{
		OutputRMSdBFS:    e2e.RMSdBFS(out[shift : shift+len(c.clean)]),
		DelaySamples:     delay,
		PauseNoiseDropDB: e2e.RMSdBFS(noisyPauses) - e2e.RMSdBFS(outPauses),
	}
}

func TestE2E_ServeFiltersNoisyClipFromTestMic_MeetsThresholdsAndLeavesNoProcess(t *testing.T) {
	limits, err := e2e.LoadThresholds("../..")
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	settings := config.Settings{AttenuationLimitDB: 100}
	settings.Mic = pwtest.TestMic
	settings.Model = "dfn3"
	if err := pwtest.Ready(pwtest.Plugin(home)); err != nil {
		t.Fatal(err)
	}
	c := buildClip(t)
	startTestMic(t)
	serve, serveErr, filterConf := startServe(t, t.TempDir(), settings)

	recorded := record(t, c.noisy)
	if err := waitExit(t, serve, syscall.SIGTERM, 5*time.Second); err != nil {
		t.Errorf("spoka serve after SIGTERM: %v, want exit 0", err)
	}

	in, out := channels(recorded)
	if !slices.ContainsFunc(out, func(v float64) bool { return v != 0 }) {
		t.Fatalf("spoka channel (FR) of the %d recorded frames is empty or silent", len(out))
	}
	m := measure(t, c, in, out)
	if fails := e2e.Check(limits, m); fails != nil {
		t.Errorf("e2e.Check(%+v) = %q, want no failures", m, fails)
	}
	if serveErr.String() != "" {
		t.Errorf("spoka serve stderr = %q, want empty", serveErr.String())
	}
	if filter := []string{"pipewire", "-c", filterConf}; running(filter...) {
		t.Errorf("the filter %q of spoka serve still runs after spoka exited", filter)
	}
}
