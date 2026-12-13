// Package pwconf renders the PipeWire filter-chain config that runs DeepFilterNet3 on the chosen mic.
package pwconf

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/i-skidanov/spoka/internal/config"
)

// PluginFile is the file name of the LADSPA plugin inside a model directory.
const PluginFile = "libdeep_filter_ladspa.so"

// Render returns the filter-chain config text for s running the LADSPA plugin at plugin.
func Render(s config.Settings, plugin string) (string, error) {
	if s.Mic == "" {
		return "", errors.New("mic is not set")
	}
	if err := config.Validate(s); err != nil {
		return "", err
	}
	if strings.ContainsFunc(plugin, unicode.IsControl) {
		return "", errors.New("plugin path contains a control character")
	}
	return fmt.Sprintf(template, escape.Replace(plugin), s.AttenuationLimitDB, escape.Replace(s.Mic), config.OwnNode), nil
}

// escape makes a value safe inside a double-quoted SPA-JSON string.
var escape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

const template = `# Spoka: physical mic -> DeepFilterNet3 (LADSPA) -> virtual source "Spoka". Generated, do not edit.
context.properties = { log.level = 2 }
context.spa-libs = { audio.convert.* = audioconvert/libspa-audioconvert support.* = support/libspa-support }
context.modules = [
  { name = libpipewire-module-rt args = { nice.level = -11 } flags = [ ifexists nofail ] }
  { name = libpipewire-module-protocol-native }
  { name = libpipewire-module-client-node }
  { name = libpipewire-module-adapter }
  { name = libpipewire-module-filter-chain
    args = {
      node.description = "Spoka"
      media.name = "Spoka"
      filter.graph = {
        nodes = [
          { type = ladspa name = dfn label = deep_filter_mono
            plugin = "%s"
            control = { "Attenuation Limit (dB)" = %d } }
        ]
      }
      audio.rate = 48000
      audio.channels = 1
      audio.position = [ MONO ]
      capture.props = {
        node.name = "spoka_in"
        target.object = "%s"
        node.passive = true
      }
      playback.props = {
        node.name = "%s"
        node.description = "Spoka"
        media.class = "Audio/Source"
      }
    }
  }
]
`
