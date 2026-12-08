# GTA VI Spotify Radio (PS5 + Windows)

**[简体中文](README.md) | [English](README_EN.md)**

将 **Spotify** 无缝接入越狱版 PS5 *Grand Theft Auto VI* (`PPSA38500`) 的原生游戏内电台轮盘！  
基于 `VI-Patch` 的原生 Custom Radio 音频环（`RI_STATE`）、实机贴图接口与手柄控制转发开发，**不修改 `vi-patch.elf`，与 `LPZ-Framegen` + `VI-Patch` 完全共存**。

> [!CAUTION]
> **⚠️ 重要提醒：必须先在 PS5 上安装以下前置插件才能使用！**  
> 本程序**无法独立运行于未安装前置补丁的 GTA VI**，使用前请务必确认 PS5 已安装并启用：
> 1. **【必需】[`VI-Patch` (v1.9.5+)](https://github.com/ZiZc3/VI-Patch)** — 提供游戏内 Custom 电台轮盘、`RI_STATE` 音频注入环与手柄切歌转发（必须在 `/data/vi-patch/vipatch.txt` 中开启 `Custom radio=1`）。
> 2. **【必需】[`elfldr` (PS5 Payload Loader)](https://github.com/ps5-payload-dev/elfldr)** — 监听 PS5 局域网 TCP `9021` 端口，用于 PC 端一键自动推送 `vi-spotify.elf`。
> 3. **【可选共存】[`LPZ-Framegen`](https://github.com/Lilpez/LPZ-Framegen)** — 已实测与本插件 + `VI-Patch` 100% 完美共存。

> [!IMPORTANT]
> **开发与实机验证环境说明**  
> 本项目目前在 **PS5 固件 13.6**（越狱环境 + *Grand Theft Auto VI* `PPSA38500` 中文版 / 英文版）与 **Windows 11 PC** 上完成开发与完整实机联调验证。  
> 凡是能够正常运行 **[`VI-Patch` v1.9.5+](https://github.com/ZiZc3/VI-Patch)** 的 PS5 越狱固件理论上均可通用，欢迎在 Issues 反馈其他固件版本的实测结果。

---

## 实机演示视频 (PS5 13.6 实录)

> 点击下方实机截图即可播放 / 查看完整 **50 秒 PS5 13.6 实机录屏（含车载 Spotify 音乐、原生电台轮盘歌名显示、`L2 / R2` 手柄切歌、下车静音与上车恢复）**：

[![GTA VI PS5 Spotify Radio 实机演示视频](docs/demo-cover.jpg)](https://github.com/NEKOSAIKO/GTA6-Spotify-Radio/releases/download/v1.2.3/gta6-spotify-demo.mp4)

👉 **[点击观看 / 下载完整实机演示视频 (720p 立体声 MP4, 7.6 MB)](https://github.com/NEKOSAIKO/GTA6-Spotify-Radio/releases/download/v1.2.3/gta6-spotify-demo.mp4)**

---

## 目录

- [核心功能](#核心功能)
- [必备前置插件与环境要求](#必备前置插件与环境要求)
- [快速上手（一键双击版，推荐）](#快速上手一键双击版推荐)
- [进阶：如何让电脑完全静音、只在 PS5 放歌？](#进阶如何让电脑完全静音只在-ps5-放歌)
- [游戏内手柄操作说明](#游戏内手柄操作说明)
- [工作原理与端口说明](#工作原理与端口说明)
- [常见问题排查 (FAQ)](#常见问题排查-faq)
- [从源码自行编译](#从源码自行编译)
- [致谢与免责声明](#致谢与免责声明)

---

## 核心功能

- **单文件多语言一键启动**：`GTA6-Spotify-Radio.exe` 仅约 8 MB，零外部 DLL 依赖，**已内嵌 PS5 端 `vi-spotify.elf`**，支持 **简体中文 / 繁體中文 / English / 日本語** 实时切换，配置自动保存。
- **按需智能推送 & 版本自动更新**：启动时先检测 PS5 是否已运行最新版 `vi-spotify.elf`——已在运行则 0.1 秒秒连不打断播放；未运行（如刚重启主机）或版本过旧时才自动推送到 `:9021`。
- **原生车载音响体验**：通过局域网将 48 kHz 16-bit 立体声 PCM 直接写入 GTA VI 的 `RI_STATE` 环形缓冲区，完美保留车内环绕混响、下车淡出、暂停菜单静音、过场降音等全部原生音效。
- **持久化 Spotify 绿色电台图标 & PC 端实时专辑封面**：自动在 PS5 写入 `/data/vi-patch/radio/cover.png` 与 `covers/0.rgba`，由 GTA VI 自身渲染线程通过 `VI-Patch` 原生加载 Spotify 绿色图标（重启 PS5 后依然持久保留、零 GPU 内存注入崩溃风险）；PC 伴侣界面同时实时展示每首歌的高清专辑封面。
- **中文版 GTA VI 轮盘歌名兼容 + 日语歌名防缺字**：
  - 自动接管 `VI-Patch v1.9.5` 在中文版 GTA VI 下因本地化文本导致的轮盘文字锁死问题，让中文/英文歌名正常刷新；
  - 内置日语假名转 Hepburn 罗马音 + 常见日式汉字/繁体转简体字库适配（可开关），彻底解决中文版 GTA VI 缺平假名/片假名字形导致日语歌显示空白的问题（PC 端界面仍保留原版日文）。
- **实时音量增益滑条（20% ~ 300%）**：内置平滑 `tanh` 软限幅防爆音放大器，开车时可在界面随时拖动滑条实时调大/调小游戏内音乐音量，无需重启推流。
- **电脑端完全静音隔离方案**：支持选择指定 Windows 播放设备（如闲置光纤口、显示器无声接口或 VB-Cable 虚拟声卡）单独捕获 Spotify，实现电脑耳机 0 声音外放、且不串入其他电脑软件声音。
- **游戏手柄双向控制**：支持在游戏内按 `R2 / L2`（或 `L3 + 左/右`）实时切下一首/上一首，支持下车/换台超过 1.5 秒自动暂停、回 Custom 台自动恢复。

---

## 必备前置插件与环境要求

使用前请确认以下 **PS5 端** 与 **PC 端** 全部准备就绪：

### 1. PS5 端必备前置插件
| 插件 / 组件 | 必需？ | 说明与配置要求 |
| :--- | :---: | :--- |
| **PS5 越狱环境** | **必需** | 本项目在 **PS5 固件 13.6** 实机开发测试通过。 |
| **[`elfldr` (Payload Loader)](https://github.com/ps5-payload-dev/elfldr)** | **必需** | 项目地址：https://github.com/ps5-payload-dev/elfldr <br>需开启局域网 ELF 接收端口（默认 **TCP `9021`**），用于一键推送 `vi-spotify.elf`（或手动将 `vi-spotify.elf` 放入 PS5 自启目录）。 |
| **[`VI-Patch` v1.9.5+](https://github.com/ZiZc3/VI-Patch)** | **必需** | 项目地址：https://github.com/ZiZc3/VI-Patch <br>负责解锁游戏内 Custom 电台、`RI_STATE` 音频注入环、轮盘贴图/文字钩子及 UDP `9112` 手柄指令转发。<br>**必须配置**：确保 PS5 路径 `/data/vi-patch/vipatch.txt` 中包含：`Custom radio=1` |
| **[`LPZ-Framegen`](https://github.com/Lilpez/LPZ-Framegen)** | 可选 | 项目地址：https://github.com/Lilpez/LPZ-Framegen <br>完全兼容共存，无需关闭或修改任何设置。 |
| **`vi-spotify.elf`** | 内置 | **无需用户手动安装到 PS5！** 已直接内嵌在 PC 端 `GTA6-Spotify-Radio.exe` 中，启动时按需自动推送到 PS5 内存运行（也提供独立 `.elf` 供进阶玩家配置 PS5 开机自启）。 |

> [!TIP]
> **无需手动往 PS5 拷贝任何 MP3/WAV 文件！**  
> `vi-spotify.elf` 启动时会自动检测 `/data/vi-patch/radio/`；若里面没有音频文件，会自动生成一个极小的静音占位文件 `spotify_placeholder.wav` 及 `folders.txt`，以触发 `VI-Patch` 激活 Custom 电台并接管 `UDP 9118 / 9112` 端口。

### 2. PC 端环境要求
- **操作系统**：Windows 10 / Windows 11（64 位），与 PS5 处于**同一局域网**。
- **音乐播放器**：
  - **推荐**：安装 Windows **官方 Spotify 桌面端**，或直接用浏览器打开 [open.spotify.com](https://open.spotify.com) 播放。
  - **手机遥控**：只要电脑开着官方 Spotify 客户端，你的手机 / Mac / 平板上的 Spotify App 依然可以通过**官方 Spotify Connect** 直接投射和控制电脑放歌！
  - **其他播放器也通用**：理论上支持所有接入 Windows 媒体中心（SMTC）的播放器（Apple Music、网易云音乐、QQ 音乐、浏览器 YouTube Music 等）。

> [!NOTE]
> **为什么推荐「官方 Spotify + Windows 音频模式」而不是无客户端 `go-librespot`？**  
> Spotify 服务器端近期对大量账号启用了 **PlayPlay DRM 校验**，会拒绝所有第三方开源 `librespot` 客户端获取音频密钥（报错 `failed retrieving aes key with code 1`）。采用「官方 Spotify 桌面端/网页版 + WASAPI Loopback + SMTC」方案可以 **100% 绕开 PlayPlay 限制**，同时免费版/Premium 账号都能用，且手机官方 Spotify Connect 照样能远程切歌。  
> （如果你拥有不受 PlayPlay 限制的老号，程序里依然保留了可选的 `go-librespot` 模式。）

---

## 快速上手（一键双击版，推荐）

1. 前往本仓库右侧 **[Releases](../../releases)** 页面下载最新版 **`GTA6-Spotify-Radio.exe`**（单文件，可放到桌面任意位置）。
2. 在 PS5 上完成越狱，确认已启动 `elfldr`（`:9021`）并已推送 **`VI-Patch` v1.9.5+**（以及可选的 `LPZ-Framegen`），启动 *Grand Theft Auto VI*。
3. 在 Windows 电脑上打开 **官方 Spotify**（或网页版 `open.spotify.com`）开始放歌。
4. 双击运行 **`GTA6-Spotify-Radio.exe`**：
   - 右上角可切换语言：**简体 / 繁體 / EN / 日本語**；
   - 填入你的 **PS5 局域网 IP**（可在 PS5「设置 → 网络 → 查看连接状态」中查看，例如 `192.168.1.100`）；
   - 端口保持默认 **`9125`**；
   - 保持勾选「按需自动推送内置 `vi-spotify.elf`」和「日语歌名自动转罗马音 + 简中字库适配」；
   - 点击 **「▶ 一键启动电台推流」**。
5. 稍等 1~2 秒，PS5 右上角会弹出通知 `VI-Spotify: Ready on TCP :9125 (Custom Radio)`，PC 界面状态灯变绿。
6. 在 GTA VI 里上车，打开电台轮盘切换到 **Custom** 电台：
   - 轮盘图标会自动变为 **Spotify 绿色圆标 / 当前播放歌曲的专辑封面**；
   - 轮盘文字实时显示歌名与歌手；
   - 车载音响开始播放高音质 Spotify 音乐！
   - 如果觉得音量偏小，直接拖动界面右侧的 **「🔊 游戏内电台音量增益」滑条（默认 `160%`，最高 `300%`）**，实时生效。

---

## 进阶：如何让电脑完全静音、只在 PS5 放歌？

由于 Windows WASAPI Loopback 默认捕获“默认扬声器”的声音（直接给扬声器静音会导致捕获不到音频），如果你想**电脑耳机完全安静**且**不把 Discord / 浏览器视频的声音串进 GTA VI**，只需 **2 步** 把 Spotify 路由到一个闲置/虚拟无声输出设备即可：

1. 点击本程序界面中的 **「音量合成器」** 按钮（自动打开 Windows「设置 → 系统 → 声音 → 音量合成器」）。
2. 找到 **Spotify**，展开后将其 **「输出设备」** 改为你电脑上**未接音箱的闲置输出口**，例如：
   - 主板自带的 **`Realtek Digital Output (SPDIF)`**（光纤数字口，几乎所有台式机都有，完全无声）
   - 或无扬声器的显示器音频 **`HDMI / DisplayPort Monitor Audio`**
   - 如果上述都没有，可免费安装轻量虚拟声卡 [VB-Cable](https://vb-audio.com/Cable/)，将 Spotify 输出设为 `CABLE Input`
   - *注意：保持该闲置/虚拟设备的 Windows 音量为 `100%` 且不要静音。*
3. 回到 **`GTA6-Spotify-Radio.exe`**，在 **「捕获音频设备」** 下拉框里选择**同一个设备**（例如 `Realtek Digital Output`），重新点启动即可！

**效果**：电脑耳机彻底无声、可以正常看视频开麦聊天不串音，PS5 游戏内满音量纯净播放 Spotify！

---

## 游戏内手柄操作说明

在 GTA VI 车内打开电台轮盘并选中 **Custom** 台时：

| 手柄操作 | 功能 |
| :--- | :--- |
| **`R2`** 或 **`L3 + 右`** | 切下一首歌（自动清空缓冲，零残音） |
| **`L2`** 或 **`L3 + 左`** | 切上一首歌 |
| **下车 / 切换其他电台 > 1.5 秒** | 可选自动暂停 Spotify 播放（回到 Custom 台自动恢复，可在界面开关） |
| **VI-Patch 设置页音量滑块** | 同步调节 PS5 端音频环基础增益 |

> 你也可以直接在 PC 端界面点击 **⏮ 上一首 / ⏯ 播放暂停 / ⏭ 下一首**，或用手机 Spotify App 直接切歌选歌单。

---

## 工作原理与端口说明

```text
┌──────────────────────────────────────────────────────────┐
│                     Windows 10/11 PC                     │
│  Official Spotify Desktop / Web (手机 Spotify Connect 遥控) │
│        │ (WASAPI Loopback 48kHz)     │ (Windows SMTC)    │
│        ▼                             ▼                   │
│  GTA6-Spotify-Radio.exe (Go, 零依赖单文件, 含内嵌 ELF)     │
│   ├─ 本地多语言 GUI: http://127.0.0.1:18666              │
│   ├─ 实时软限幅增益 (20%~300%) + 日语罗马音/简中字库适配    │
│   ├─ 128×128 圆形专辑封面缩放                              │
│   └─ VSP1 局域网二进制协议 ◄──────────────► TCP :9125     │
└───────────────────────────────────────┬──────────────────┘
                                        │ 局域网 LAN
┌───────────────────────────────────────▼──────────────────┐
│                 PS5 (Firmware 13.6 越狱)                  │
│  vi-spotify.elf (C Payload, ps5-payload-sdk v0.50)       │
│   ├─ 接收 elfldr 一键推送 (TCP :9021)                     │
│   ├─ 独占锁 UDP 127.0.0.1:9118 (防止 vi-radio.elf 冲突)   │
│   ├─ 监听 UDP 127.0.0.1:9112 (接收 VI-Patch 手柄切歌指令)  │
│   └─ 直接物理页表读写 GTA VI (PPSA38500) 内存:            │
│       ├─ RI_STATE (0xE7C6E00): 48kHz S16LE 立体声 PCM     │
│       ├─ RI_TITLE / RI_LBL_A: 实时歌名 (含中文版轮盘接管)  │
│       └─ IP_CUR -> grcTexture: 128×128 实时专辑封面贴图    │
└──────────────────────────────────────────────────────────┘
```

详细二进制帧协议请查看 [docs/PROTOCOL.md](docs/PROTOCOL.md)。

---

## 常见问题排查 (FAQ)

<details>
<summary><b>1. 轮盘一直显示 "Custom"，没有显示歌名？</b></summary>

- 确认 PS5 上正在运行最新版 `vi-spotify.elf`（在界面点一次「仅推送 vi-spotify.elf」或在启动时保持勾选自动推送）；
- 确认游戏内已经在车上打开过一次电台轮盘并选中过 Custom（`VI-Patch` 会在首次打开轮盘时捕获文本对象，随后 `vi-spotify.elf` 会自动接管本地化文本对象）。
</details>

<details>
<summary><b>2. 日语歌曲在中文版 GTA VI 里不显示或漏字？</b></summary>

- 中文版 GTA VI 游戏字库不包含平假名、片假名和部分日式新字体汉字。请确保界面勾选了 **「日语歌名自动转罗马音 + 简中字库适配」**（默认已勾选）。如果你玩的是**日文版 GTA VI**，可以取消勾选以显示原版假名。
</details>

<details>
<summary><b>3. 手柄按 R2/L2 没法切歌？</b></summary>

- 确保 PS5 上没有残留的旧 `vi-radio.elf` 占用 `UDP 9112`；
- 确认 `vi-spotify.elf` 是在 **启动推流前** 已正常绑定 `9118 / 9112`（如果此前测试过其他音频插件导致端口卡死，重启一次 PS5 后重新越狱启动即可彻底恢复）；
- 检查界面日志在按手柄 `R2/L2` 时是否出现 `[ps5->windows] cmd=NEXT/PREV`。
</details>

<details>
<summary><b>4. 游戏里听不到声音，或提示连不上 PS5？</b></summary>

- 确认 PC 与 PS5 在同一局域网、且 Windows 防火墙未拦截本程序出站连接；
- 确认 `/data/vi-patch/vipatch.txt` 中设置了 `Custom radio=1` 且 `VI-Patch` 已成功注入 GTA VI；
- 确认在「捕获音频设备」下拉框选中的设备正是 Spotify 当前输出音频的设备，且该设备音量未被静音；
- 可先将模式切换为 **「内置合成器测试旋律」**，用于 10 秒内快速排查音频链路是否打通。
</details>

<details>
<summary><b>5. 游戏里音乐声音比原版电台小？</b></summary>

- 检查 Windows 音量合成器里对应输出设备和 Spotify 自身的音量是否都拉到了 `100%`；
- 直接向右拖动本程序界面里的 **「🔊 游戏内电台音量增益」滑条**（推荐 `160% ~ 220%`），带防爆音软限幅，实时生效。
</details>

<details>
<summary><b>6. 为什么我退出界面后还在后台运行，或者想彻底关闭？</b></summary>

- 点击浏览器/应用窗口右上角的 `×` 只会关闭界面窗口（方便挂在后台继续推流）；要彻底退出后台程序，请点击界面右上角的红色 **「退出程序」** 按钮。
</details>

---

## 从源码自行编译

本项目支持在 **Windows 原生环境** 一键编译 PS5 `.elf` 和 Windows `.exe`（无需 WSL / Docker）：

### 编译依赖
- **PS5 端 (`ps5/vi_spotify.c`)**：
  - [ps5-payload-dev/sdk](https://github.com/ps5-payload-dev/sdk)（v0.50+），解压至 `.tools/ps5-payload-sdk/`
  - [llvm-mingw](https://github.com/mstorsjo/llvm-mingw)（含 `clang` + `ld.lld`），解压至 `.tools/llvm-mingw-*/`
- **Windows 伴侣端 (`companion/`)**：
  - Go 1.22+（零第三方 Go 模块依赖，纯标准库 + `CGO_ENABLED=0`）

### 编译命令
```powershell
# 1. 编译 PS5 Payload -> dist/vi-spotify.elf
powershell -ExecutionPolicy Bypass -File ps5\build.ps1

# 2. 自动嵌入 vi-spotify.elf、运行全部单元测试并编译单文件 GUI 版与 CLI 版
#    输出: dist/GTA6-Spotify-Radio.exe 与 dist/gta6-spotify-companion.exe
powershell -ExecutionPolicy Bypass -File companion\build.ps1
```

---

## 致谢与免责声明

- **[ZiZc3/VI-Patch](https://github.com/ZiZc3/VI-Patch)** — 提供了极为优雅的 GTA VI Custom Radio 音频注入环、轮盘标签及实时贴图接口。
- **[ps5-payload-dev/sdk](https://github.com/ps5-payload-dev/sdk)** — 开源 PS5 Payload 开发工具链。
- **[Lilpez/LPZ-Framegen](https://github.com/Lilpez/LPZ-Framegen)** — 共存测试参考。
- **[devgianlu/go-librespot](https://github.com/devgianlu/go-librespot)** — 可选传统 Spotify Connect 后端支持。

本项目仅供个人技术研究与自制插件学习交流使用，不包含任何游戏受版权保护的资源文件，与 Rockstar Games、Take-Two Interactive、Sony Interactive Entertainment 或 Spotify AB 无任何官方关联。
