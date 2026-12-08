# Spoka

Spoka removes background noise from your microphone on Linux, in Zoom, Meet, Telegram, the browser and any other app.

It adds a microphone named **Spoka** that carries your voice without the noise. You choose it in an app the same way you choose a headset.

- Everything runs on your computer's processor. You need no account and no graphics card.
- It uses about 155 MB of RAM.
- It delays your voice by at most 60 ms: the end-to-end test checks this limit and passes on the tested machine.
- It cleans what others hear from you, not what you hear from them.

## How it works

1. `spoka start` installs a background service named `spoka` (a systemd user service) that starts at every login.
2. The service feeds your real microphone through the DeepFilterNet3 noise filter, inside PipeWire, the program that handles sound on most current Linux desktops.
3. The result appears as the microphone **Spoka**. Your real microphone and your default input stay as they are.

## Requirements

- Linux with PipeWire as the sound server. To check, run `pactl info | grep "Server Name"`. It must print a line with `on PipeWire`, for example `Server Name: PulseAudio (on PipeWire 1.0.5)`.
- systemd, which almost every desktop distribution uses.
- Go 1.21 or newer, only to install Spoka. Check with `go version`. Go then downloads the newer Go version that Spoka needs by itself. To install Go on Ubuntu or Debian, run `sudo apt install golang-go`; for other systems, see [go.dev/doc/install](https://go.dev/doc/install).

Spoka was tested on Ubuntu 24.04 with PipeWire 1.0.5 and systemd 255, on an x86_64 processor. Other distributions and ARM processors were not tested.

## Install

1. Download the noise filter. It is a separate open-source project, [DeepFilterNet](https://github.com/Rikorose/DeepFilterNet), and PipeWire loads it to process your microphone. Spoka was tested with its version 0.5.6 (about 53 MB). The command picks the file for your processor and saves it as `~/.ladspa/libdeep_filter_ladspa.so`.

   ```sh
   curl -fL --create-dirs -o ~/.ladspa/libdeep_filter_ladspa.so \
     "https://github.com/Rikorose/DeepFilterNet/releases/download/v0.5.6/libdeep_filter_ladspa-0.5.6-$(uname -m)-unknown-linux-gnu.so"
   ```

2. Install Spoka. This puts the `spoka` program in `~/go/bin`. `GOTOOLCHAIN=auto` lets Go fetch the newer Go version that Spoka needs, if yours is older.

   ```sh
   GOTOOLCHAIN=auto go install github.com/i-skidanov/spoka/cmd/spoka@latest
   ```

3. Check that the terminal finds it:

   ```sh
   spoka version
   ```

   If it prints `spoka: command not found`, add `~/go/bin` to the list of folders where the terminal looks for programs, then try again:

   ```sh
   echo 'export PATH="$PATH:$HOME/go/bin"' >> ~/.bashrc
   source ~/.bashrc
   ```

## Turn it on

1. Turn Spoka on:

   ```sh
   spoka start
   ```

   The first time, Spoka creates its config file `~/.config/spoka/config.json`, picks the first microphone that `spoka mic ls` lists, writes the service file `~/.config/systemd/user/spoka.service`, and starts the service now and at every login. It changes nothing else. Example output:

   ```
   Created config file /home/you/.config/spoka/config.json
   Microphone: Built-in Audio Analog Stereo (alsa_input.pci-0000_00_1f.3.analog-stereo)
   Spoka is on
   ```

2. Check that it works: record five seconds from **Spoka** while you talk with some noise around, then play the recording back.

   ```sh
   timeout 5 pw-record --target spoka /tmp/spoka-test.wav
   pw-play /tmp/spoka-test.wav
   ```

   You hear your voice, with the noise gone. If you hear nothing, see [If something goes wrong](#if-something-goes-wrong).

3. In your call app, open the audio settings and choose the microphone **Spoka**. To use it in every app, choose **Spoka** as the input device in your system's sound settings. This does not create a loop: Spoka listens to one named microphone, never to the default input.

## Everyday use

| Goal | Command |
|---|---|
| Check whether Spoka is on, and which microphone it uses | `spoka status` (prints `Spoka: on` when it works) |
| List microphones, numbered; `*` marks the one Spoka uses | `spoka mic ls` |
| Switch to another microphone, by its number from `spoka mic ls` | `spoka mic use 2` |
| Turn Spoka off, now and at every login; the **Spoka** microphone disappears | `spoka stop` |
| Turn it back on | `spoka start` |

`spoka help` lists every command; `spoka help COMMAND` explains one.

## Configuration

The config file is `~/.config/spoka/config.json`, or `$XDG_CONFIG_HOME/spoka/config.json` if you set that variable. Example:

```json
{
  "mic": "alsa_input.pci-0000_00_1f.3.analog-stereo",
  "attenuation_limit_db": 100,
  "plugin_path": "/home/you/.ladspa/libdeep_filter_ladspa.so"
}
```

- `mic`: the microphone Spoka listens to, as named in brackets by `spoka mic ls`. `spoka mic use` sets it for you.
- `attenuation_limit_db`: how strongly the filter may lower noise, from 0 to 100 (decibels). Default 100, the strongest. Lower values leave some background sound.
- `plugin_path`: where the filter file is. Default `~/.ladspa/libdeep_filter_ladspa.so`, written as a full path.

After you edit the file, run `spoka restart`.

## If something goes wrong

- **Apps do not show the Spoka microphone.** Run `spoka status`. If it says `Spoka: off`, run `spoka start`. If it says `Spoka: on`, check that the filter file exists at `plugin_path`, then read the service log with `journalctl --user -u spoka -n 50`.
- **`spoka: no physical microphone found — connect a microphone and try again`.** Connect a microphone and run `spoka start` again.
- **You plugged your headset in after login, and Spoka uses another microphone.** If the saved microphone is missing when Spoka starts, it uses the first one it finds and keeps your choice. Run `spoka restart` once the headset is connected.
- **`spoka: cannot read the config file …`.** The message says what is wrong in the file. Fix it, or delete the file and run `spoka stop` and `spoka start` to get the defaults.

To report a problem, open an issue at [github.com/i-skidanov/spoka](https://github.com/i-skidanov/spoka/issues) and attach the output of `spoka version`, `spoka status` and `journalctl --user -u spoka -n 50`.

## Uninstall

These commands turn Spoka off, then delete the service, the config, the program and the filter file.

```sh
spoka stop
rm ~/.config/systemd/user/spoka.service
systemctl --user daemon-reload
rm -r ~/.config/spoka
rm ~/go/bin/spoka
rm ~/.ladspa/libdeep_filter_ladspa.so
```

## Development

From a clone of this repository:

```sh
make build      # builds ./spoka
make install    # installs spoka to ~/.local/bin
make test       # fast tests, no PipeWire needed
make test-int   # tests on this machine's real PipeWire; run spoka stop first
```

The end-to-end test in `make test-int` plays a noisy clip through Spoka and checks the output level, the delay and the noise removed in speech pauses against the limits in [eval/thresholds.json](eval/thresholds.json).

## License

Spoka is under the MIT license, see [LICENSE](LICENSE).

- The DeepFilterNet filter, downloaded separately: MIT or Apache-2.0.
- Test audio in `testdata/e2e`: VCTK (CC BY 4.0) and DEMAND (CC BY-SA 3.0), see [testdata/e2e/SOURCES.md](testdata/e2e/SOURCES.md).
