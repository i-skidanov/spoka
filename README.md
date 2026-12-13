# Spoka

Spoka removes background noise from your microphone on Linux, in Zoom, Meet, Telegram, the browser and any other app.

It adds a microphone named **Spoka** that carries your voice without the noise. You choose it in an app the same way you choose a headset.

- Everything runs on your computer's processor. You need no account and no graphics card.
- It uses about 155 MB of RAM.
- It delays your voice by at most 60 ms, as measured on the tested machine.
- It cleans what others hear from you, not what you hear from them.

## How it works

1. `spoka setup` asks which noise model and which microphone to use, and downloads the model. A noise model is the filter that removes the noise; today there is one, DeepFilterNet3.
2. `spoka start` installs a background service named `spoka` (a systemd user service) that starts at every login.
3. The service feeds your real microphone through the model inside PipeWire, the program that handles sound on most current Linux desktops.
4. The result appears as the microphone **Spoka**. Your real microphone and your default input stay as they are.

## Requirements

- Linux with PipeWire as the sound server. To check, run `pactl info | grep "Server Name"`. It must print a line with `on PipeWire`, for example `Server Name: PulseAudio (on PipeWire 1.0.5)`.
- systemd, which almost every desktop distribution uses.
- An x86_64 or aarch64 processor. Check with `uname -m`.
- An internet connection during setup, to download the model from GitHub.
- Go 1.21 or newer, only to install Spoka. Check with `go version`. Spoka is built with Go 1.27; if yours is older, the install command downloads Go 1.27 for you, which needs an internet connection. To install Go on Ubuntu or Debian, run `sudo apt install golang-go`; for other systems, see [the Go installation guide](https://go.dev/doc/install).

Spoka was tested on Ubuntu 24.04 with PipeWire 1.0.5 and systemd 255, on an x86_64 processor. Other distributions and aarch64 processors were not tested.

## Install

1. Install Spoka. This puts the `spoka` program in `~/go/bin`. `GOTOOLCHAIN=auto` is what lets Go download Go 1.27 when yours is older.

   ```sh
   GOTOOLCHAIN=auto go install github.com/i-skidanov/spoka/cmd/spoka@latest
   ```

2. Check that the terminal finds it:

   ```sh
   spoka version
   ```

   If it prints `spoka: command not found`, add `~/go/bin` to the folders where the terminal looks for programs, then try again. These commands are for bash, the default shell on most distributions; other shells, such as zsh, use their own file, such as `~/.zshrc`.

   ```sh
   echo 'export PATH="$PATH:$HOME/go/bin"' >> ~/.bashrc
   source ~/.bashrc
   ```

3. Choose the model and the microphone. Type the number of each and press Enter.

   ```sh
   spoka setup
   ```

   Spoka downloads the latest DeepFilterNet3 release from [its GitHub page](https://github.com/Rikorose/DeepFilterNet), about 53 MB, into `~/.local/share/spoka/models/dfn3` (`$XDG_DATA_HOME/spoka/models/dfn3` if you set that variable). It saves your choice in `~/.config/spoka/config.json`. It changes nothing else. Example session; the version and the microphone names differ on your computer. In the microphone list, `*` marks the microphone Spoka uses now; on a first setup, that is the first one found.

   ```
     1  DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; not installed
   Model number: 1
   * 1  Family 17h/19h HD Audio Controller Analog Stereo (alsa_input.pci-0000_04_00.6.analog-stereo)
   Microphone number: 1
   Downloading libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so v0.5.6 (53 MB)…
   Model: DeepFilterNet3 (dfn3)
   Microphone: Family 17h/19h HD Audio Controller Analog Stereo (alsa_input.pci-0000_04_00.6.analog-stereo)
   Run 'spoka start' to turn Spoka on.
   ```

   If the download fails, setup leaves your files as they were; check the connection and run it again.

## Turn it on

1. Turn Spoka on:

   ```sh
   spoka start
   ```

   Spoka writes the service file `~/.config/systemd/user/spoka.service` and starts the service now and at every login. Example output:

   ```
   Microphone: Family 17h/19h HD Audio Controller Analog Stereo (alsa_input.pci-0000_04_00.6.analog-stereo)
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
| Choose the model and the microphone again | `spoka setup` |
| Apply changes you made in the config file | `spoka restart` |
| Turn Spoka off, now and at every login; the **Spoka** microphone disappears | `spoka stop` |
| Turn it back on | `spoka start` |

If Spoka is on, `spoka mic use` and `spoka setup` restart it with the new choice. `spoka help` lists every command; `spoka help COMMAND` explains one.

## Configuration

The config file is `~/.config/spoka/config.json`, or `$XDG_CONFIG_HOME/spoka/config.json` if you set that variable. `spoka setup` creates it. Example:

```json
{
  "mic": "alsa_input.pci-0000_04_00.6.analog-stereo",
  "attenuation_limit_db": 100,
  "model": "dfn3"
}
```

- `mic`: the microphone Spoka listens to, as named in brackets by `spoka mic ls`. `spoka mic use` and `spoka setup` set it.
- `attenuation_limit_db`: how strongly the filter may lower noise, from 0 to 100 (decibels). Default 100, the strongest. Lower values leave some background sound.
- `model`: the noise model, `dfn3` (DeepFilterNet3). `spoka setup` sets it.

After you edit the file, run `spoka restart`.

## If something goes wrong

- **`spoka: no model installed — run 'spoka setup'`.** Spoka has no model yet. This also happens after you update from an older Spoka version. Run `spoka setup`, then `spoka start`.
- **Apps do not show the Spoka microphone.** Run `spoka status`. If it says `Spoka: off`, run `spoka start`. If it says `Spoka: on`, read the service log with `journalctl --user -u spoka -n 50`.
- **`spoka: no physical microphone found — connect a microphone and try again`.** Connect a microphone and run the command again.
- **You plugged your headset in after login, and Spoka uses another microphone.** If the saved microphone is missing when Spoka starts, it uses the first one it finds and keeps your choice. Run `spoka restart` once the headset is connected.
- **`spoka: cannot read the config file …`.** The message says what is wrong in the file. Fix it, or delete the file and run `spoka setup` again.

To report a problem, open an issue at [github.com/i-skidanov/spoka](https://github.com/i-skidanov/spoka/issues) and attach the output of `spoka version`, `spoka status` and `journalctl --user -u spoka -n 50`.

## Uninstall

1. Turn Spoka off and delete its service file. `spoka stop` turns the service off but leaves the file, which is always in `~/.config/systemd/user`, whatever `XDG_CONFIG_HOME` holds.

   ```sh
   spoka stop
   rm ~/.config/systemd/user/spoka.service
   systemctl --user daemon-reload
   ```

2. Check whether you set the folder variables:

   ```sh
   echo "XDG_DATA_HOME=$XDG_DATA_HOME XDG_CONFIG_HOME=$XDG_CONFIG_HOME"
   ```

   Nothing after `=` means the variable is not set. Spoka uses a variable only when it holds a full path that starts with `/`.

3. Delete the downloaded model. If `XDG_DATA_HOME` is not set:

   ```sh
   rm -r ~/.local/share/spoka
   ```

   If it is set:

   ```sh
   rm -r "$XDG_DATA_HOME/spoka"
   ```

4. Optional: delete the config. Skip this step to install Spoka again later with the same settings. If `XDG_CONFIG_HOME` is not set:

   ```sh
   rm -r ~/.config/spoka
   ```

   If it is set:

   ```sh
   rm -r "$XDG_CONFIG_HOME/spoka"
   ```

5. Delete the program. If you installed it with `make install` from a clone, it is `~/.local/bin/spoka` instead.

   ```sh
   rm ~/go/bin/spoka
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

- DeepFilterNet3, which `spoka setup` downloads: MIT or Apache-2.0.
- Test audio in `testdata/e2e`: VCTK (CC BY 4.0) and DEMAND (CC BY-SA 3.0), see [testdata/e2e/SOURCES.md](testdata/e2e/SOURCES.md).
