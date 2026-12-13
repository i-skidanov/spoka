//go:build integration

// Package pwtest prepares and checks the real PipeWire for the integration tests.
package pwtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/models"
	"github.com/i-skidanov/spoka/internal/programs"
	"github.com/i-skidanov/spoka/internal/pwconf"
)

// TestMic is the node name of the test source the integration tests capture from.
const TestMic = "spoka_test_mic"

// Ready returns the exact reason the integration tests cannot run, or nil.
func Ready(plugin string) error {
	names, err := nodeNames()
	if err != nil {
		return fmt.Errorf("PipeWire is not reachable: %w", err)
	}
	if slices.Contains(names, config.OwnNode) {
		return errors.New("a spoka node is already running; stop it with spoka stop")
	}
	if _, err := os.Stat(plugin); err != nil {
		return errors.New("DeepFilterNet3 plugin not found at " + plugin)
	}
	return nil
}

// Plugin is the plugin path of the installed dfn3 model in the model directory under home.
func Plugin(home string) string {
	return filepath.Join(models.Dir(home, "dfn3"), pwconf.PluginFile)
}

// Leftovers fails when nodes the integration tests create are still in pw-dump.
func Leftovers() error {
	names, err := nodeNames()
	if err != nil {
		return err
	}
	var left []string
	for _, n := range names {
		if n == config.OwnNode || n == "spoka_in" || n == TestMic {
			left = append(left, n)
		}
	}
	if left == nil {
		return nil
	}
	return errors.New("leftover nodes after integration tests: " + strings.Join(left, ", "))
}

// AddTestMic replaces a test mic left by a crashed run with a new one; remove destroys it.
func AddTestMic() (remove func() error, err error) {
	if err := pwCLI("destroy", TestMic); err != nil {
		return nil, err
	}
	props := "{ factory.name=support.null-audio-sink node.name=" + TestMic +
		" media.class=Audio/Source object.linger=true audio.position=[MONO] }"
	if err := pwCLI("create-node", "adapter", props); err != nil {
		return nil, err
	}
	return func() error { return pwCLI("destroy", TestMic) }, nil
}

// pwCLI runs pw-cli; destroying an unknown object is not an error (pw-cli exits 0).
func pwCLI(args ...string) error {
	if out, err := exec.Command("pw-cli", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("pw-cli %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return nil
}

// nodeNames lists the node.name of every node in pw-dump, in pw-dump order.
func nodeNames() ([]string, error) {
	out, err := programs.Lister{Timeout: 5 * time.Second}.Dump()
	if err != nil {
		return nil, err
	}
	var objs []struct {
		Type string `json:"type"`
		Info struct {
			Props struct {
				Name string `json:"node.name"`
			} `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(out, &objs); err != nil {
		return nil, err
	}
	var names []string
	for _, o := range objs {
		if o.Type == "PipeWire:Interface:Node" {
			names = append(names, o.Info.Props.Name)
		}
	}
	return names, nil
}
