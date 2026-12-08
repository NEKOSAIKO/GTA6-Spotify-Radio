# GTA VI Spotify Radio (PS5 + Windows)

**[简体中文](README.md) | [English](README_EN.md)**

Stream **Spotify** seamlessly into the native in-game radio wheel of jailbroken PS5 *Grand Theft Auto VI* (`PPSA38500`)!  
Built on top of `VI-Patch`'s native Custom Radio PCM ring buffer (`RI_STATE`), live wheel texture hook, and UDP `9112` controller forwarding — **requires zero modifications to `vi-patch.elf` and coexists cleanly with `LPZ-Framegen` + `VI-Patch`**.

> [!CAUTION]
> **⚠️ REQUIRED PREREQUISITE PLUGINS (MUST BE INSTALLED FIRST)**  
> This tool **cannot work standalone** — you MUST have the following PS5 plugins installed and active before running it:
> 1. **[REQUIRED] [`VI-Patch` (v1.9.5+)](https://github.com/ZiZc3/VI-Patch)** — Provides the in-game Custom Radio wheel, `RI_STATE` PCM ring buffer, and controller forwarding (`Custom radio=1` in `/data/vi-patch/vipatch.txt`).
> 2. **[REQUIRED] [`elfldr` (PS5 Payload Loader)](https://github.com/ps5-payload-dev/elfldr)** — Listens on LAN TCP `9021` so the PC companion can auto-push `vi-spotify.elf`.
> 3. **[Optional, Coexists Cleanly] [`LPZ-Framegen`](https://github.com/Lilpez/LPZ-Framegen)** — Verified 100% compatible alongside `VI-Patch` + `GTA6-Spotify-Radio`.

> [!IMPORTANT]
> **Development & Tested Environment**  
> Currently developed and verified on **PS5 Firmware 13.6** (jailbroken + *Grand Theft Auto VI* `PPSA38500`) with a **Windows 11 PC**.  
> Other jailbroken PS5 firmwares supported by **[`VI-Patch` v1.9.5+](https://github.com/ZiZc3/VI-Patch)** and `ps5-payload-sdk` should also work — feedback via Issues is welcome!

---

## Live Demo Video (Captured on PS5 FW 13.6)

[![GTA VI PS5 Spotify Radio Live Demo](docs/demo-cover.jpg)](https://github.com/NEKOSAIKO/GTA6-Spotify-Radio/releases/download/v1.2.3/gta6-spotify-demo.mp4)

👉 **[Watch / Download Full Demo Video (720p Stereo MP4, 7.6 MB)](https://github.com/NEKOSAIKO/GTA6-Spotify-Radio/releases/download/v1.2.3/gta6-spotify-demo.mp4)**

---

## Key Features

- **Single-File Multilingual GUI (`.exe`)**: `GTA6-Spotify-Radio.exe` (~8 MB, zero external DLL dependencies, **embeds `vi-spotify.elf` inside**). Supports **简体中文 / 繁體中文 / English / 日本語** live switching with persistent `config.json`.
- **Smart On-Demand ELF Push**: Probes PS5 first — if the latest `vi-spotify.elf` is already running, it connects instantly without restarting audio; if not running (e.g., after a PS5 reboot) or outdated, it automatically pushes the built-in payload to `elfldr` (`:9021`).
- **Native In-Car Audio Engine**: Feeds 48 kHz 16-bit Stereo PCM directly into GTA VI's `RI_STATE` ring buffer, preserving native in-car acoustics/reverb, exit-vehicle fade, pause menu mute, and cutscene ducking.
- **Persistent Spotify Green Wheel Emblem & PC Live Album Art**: Automatically installs `/data/vi-patch/radio/cover.png` and `covers/0.rgba` on PS5 so `VI-Patch` uploads the crisp Spotify green radio emblem natively through GTA VI's own render thread (persists across PS5 reboots with zero GPU memory poke crash risk), while the PC GUI displays live album art for every track.
- **Localized Wheel Adoption + Japanese Romaji Transliteration**:
  - Automatically adopts non-English localized GTA VI radio wheel labels (fixing `VI-Patch v1.9.5`'s English-only label check on Chinese/localized game versions);
  - Optional built-in Hepburn Romaji + JP Kanji → Simplified Hanzi normalizer so Japanese songs render cleanly on non-Japanese GTA VI font atlases (can be toggled off for Japanese GTA VI).
- **Live Volume Boost Slider (20% ~ 300%)**: Built-in smooth `tanh` soft-limiter amplifier adjustable in real time while driving without restarting the stream.
- **100% Silent PC Setup**: Includes a WASAPI playback device picker + one-click Windows Volume Mixer shortcut so you can route Spotify to an unused/virtual audio output (e.g. SPDIF Digital Output, silent HDMI monitor, or VB-Cable) — zero sound from PC speakers/headset and zero audio bleed from other PC apps.
- **Bidirectional DualSense Controls**: Press `R2 / L2` (or `L3 + Left/Right`) in-game to skip tracks, plus optional auto-pause when leaving your vehicle or switching away from Custom (> 1.5s).

---

## Prerequisites & Required Plugins

### PS5 Side
| Requirement | Required? | Notes |
| :--- | :---: | :--- |
| **Jailbroken PS5** | **Yes** | Developed and verified on **PS5 Firmware 13.6**. |
| **[`elfldr` (Payload Loader)](https://github.com/ps5-payload-dev/elfldr)** | **Yes** | https://github.com/ps5-payload-dev/elfldr — Listening on LAN **TCP `9021`** for one-click payload delivery (or place `vi-spotify.elf` in your PS5 autoload directory). |
| **[`VI-Patch` v1.9.5+](https://github.com/ZiZc3/VI-Patch)** | **Yes** | https://github.com/ZiZc3/VI-Patch — Must have `Custom radio=1` enabled in `/data/vi-patch/vipatch.txt`. |
| **[`LPZ-Framegen`](https://github.com/Lilpez/LPZ-Framegen)** | Optional | https://github.com/Lilpez/LPZ-Framegen — 100% compatible coexistence. |
| **`vi-spotify.elf`** | Built-in | **No manual PS5 installation required** — embedded inside `GTA6-Spotify-Radio.exe` and pushed on demand. |

> No manual MP3/WAV files are needed on PS5: `vi-spotify.elf` automatically creates a tiny silent placeholder WAV and `folders.txt` under `/data/vi-patch/radio/` so `VI-Patch` activates the Custom station cleanly.

### Windows PC Side
- **Windows 10 / 11 (64-bit)** on the same LAN as your PS5.
- **Official Spotify Desktop** or **Web Player** (`https://open.spotify.com`) — your phone/Mac Spotify app can still remotely control playback via official Spotify Connect! (Also works with Apple Music, YouTube Music, or any Windows SMTC-compatible media player.)

> **Why Official Spotify + WASAPI/SMTC instead of headless `go-librespot`?**  
> Spotify's PlayPlay DRM now rejects open-source `librespot` audio key requests (`aes key code 1`) on many accounts. Capturing official Spotify via Windows WASAPI Loopback + SMTC bypasses PlayPlay 100% cleanly on both Free and Premium accounts. (Legacy `go-librespot` mode remains available for unaffected accounts.)

---

## Quick Start

1. Download **`GTA6-Spotify-Radio.exe`** from **[Releases](../../releases)**.
2. Jailbreak your PS5, ensure `elfldr` (`:9021`) and **`VI-Patch` v1.9.5+** (`Custom radio=1`) are active, and launch *Grand Theft Auto VI*.
3. Start playing music in official **Spotify Desktop** (or `open.spotify.com`).
4. Double-click **`GTA6-Spotify-Radio.exe`**, enter your **PS5 LAN IP** (keep port `9125`), and click **▶ Start Radio Stream**.
5. Enter a vehicle in GTA VI and tune the radio wheel to **Custom**!

### Silent PC Mode (2 Steps)
1. Click **Volume Mixer** inside the app and set **Spotify**'s output device to any unused/silent output on your PC (such as `Realtek Digital Output`, a speakerless HDMI/DP monitor, or free [VB-Cable](https://vb-audio.com/Cable/)). Keep that device at 100% volume and unmuted.
2. Select that same device in the app's **Capture Audio Device** dropdown and click Start. Your PC speakers/headset stay 100% silent while GTA VI plays full-volume isolated Spotify audio.

---

## In-Game Controls

| Controller Input | Action |
| :--- | :--- |
| **`R2`** or **`L3 + Right`** | Next track (instant buffer flush) |
| **`L2`** or **`L3 + Left`** | Previous track |
| **Leave car / switch station > 1.5s** | Auto-pause Spotify (optional; auto-resumes when returning to Custom) |

---

## Building from Source (Native Windows, No WSL/Docker)

1. Place `ps5-payload-dev/sdk` (v0.50+) in `.tools/ps5-payload-sdk/` and `llvm-mingw` (`clang` + `ld.lld`) in `.tools/llvm-mingw-*/`.
2. Install Go 1.22+ (zero external Go module dependencies).
3. Run:
   ```powershell
   powershell -ExecutionPolicy Bypass -File ps5\build.ps1
   powershell -ExecutionPolicy Bypass -File companion\build.ps1
   ```
   Outputs: `dist/vi-spotify.elf`, `dist/GTA6-Spotify-Radio.exe`, and `dist/gta6-spotify-companion.exe`.

---

## Credits & Disclaimer

- [ZiZc3/VI-Patch](https://github.com/ZiZc3/VI-Patch) — Custom Radio audio injection ring, live wheel label, and live icon hooks.
- [ps5-payload-dev/sdk](https://github.com/ps5-payload-dev/sdk) — PS5 payload SDK.
- [devgianlu/go-librespot](https://github.com/devgianlu/go-librespot) — Optional legacy Spotify Connect engine.

This project is an independent open-source homebrew utility containing no copyrighted game assets, and is not affiliated with Rockstar Games, Take-Two Interactive, Sony Interactive Entertainment, or Spotify AB.
