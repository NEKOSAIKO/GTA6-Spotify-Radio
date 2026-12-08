# GTA VI Spotify Radio — 架构与通信协议规范 (VSP1)

本项目为 PS5 越狱版 *Grand Theft Auto VI* (`PPSA38500`) 提供基于 **Spotify Connect** 的游戏内原生电台插件，完全复用 `VI-Patch` 的 Custom 电台轮盘、`RI_STATE` 音频环形缓冲区及 `UDP 9112/9118` 控制接口，无需修改 `vi-patch.elf`，与 `LPZ-Framegen` + `VI-Patch` 无缝共存。

---

## 1. 总体架构（路线 A）

```text
[手机 / PC Spotify App]
        │  Spotify Connect 投射至 "GTA VI Radio"
        ▼
[Windows 伴侣端 (Go)]
  ├─ Spotify Connect 引擎 (go-librespot，支持原生 Windows 静音 PCM 管道 + REST/WS 控制)
  ├─ 音频重采样 (44.1 kHz / 任意采样率 → 48000 Hz S16LE Stereo)
  ├─ 专辑封面处理 (下载 JPG/PNG → 居中裁切缩放 128×128 RGBA8888, 64 KB)
  ├─ 内置 ELF 推送器 (TCP <PS5_IP>:9021 一键注入 vi-spotify.elf)
  └─ VSP1 局域网客户端 (TCP <PS5_IP>:9125 双工帧协议)
        │  LAN TCP :9125
        ▼
[PS5 端: vi-spotify.elf (纯 C, ps5-payload-sdk v0.50)]
  ├─ UDP 127.0.0.1:9118 单实例锁（阻止 VI-Patch 拉起内置 vi-radio.elf）
  ├─ UDP 127.0.0.1:9112 接收 VI-Patch 游戏内手柄/设置控制指令并回传伴侣端
  ├─ 自动确保 /data/vi-patch/radio/ 存在静音占位 .wav + folders.txt（触发轮盘 Custom 台）
  └─ GTA VI (PPSA38500) 内存桥接：
       ├─ RI_STATE (0xE7C6E00): 48kHz S16LE 立体声环形缓冲区、gain、flush
       ├─ RI_TITLE (0xE7C6CC0): 轮盘歌名 ("Spotify~n~歌名~n~歌手")
       ├─ IP_CUR   (0xE802D88): 实时热更新电台轮盘 128×128 RGBA 专辑封面纹理
       └─ 监听 rpos / stats[1](hits) 变化，自动检测下车/换台并可选通知伴侣端暂停/恢复
```

---

## 2. VI-Patch 共存要点

1. **抢占单实例锁**：`vi-spotify.elf` 启动后优先绑定 `UDP 127.0.0.1:9118` 和 `UDP 127.0.0.1:9112`。`vi-patch.elf` 在 `player_running()` 中检测到 `9118` 已占用后，不会再拉起内置 `vi-radio.elf`。
2. **防止重启游戏被替换**：GTA VI 每次启动时，`vi-patch.elf` 会调用 `player_restart()` 向 `9112` 发送 `"stop"` 并等待最多 2 秒看 `9118` 是否释放。因此 `vi-spotify.elf` 收到来自 `9112` 的 `"stop"` 时**不退出进程**，仅执行暂停与清空缓冲，继续持有 `9118`，避免被 `vi-radio.elf` 顶替。真正的退出通过伴侣端发送 `VSP_SHUTDOWN (0x0F)` 或创建 `/data/vi-patch/radio/spotify_stop.txt` 触发。
3. **自动静音占位文件**：`vi-patch.elf` 启动 Custom 电台前会检查 `music_present()`（`/data/vi-patch/radio/` 或 `USB:/radio/` 下至少存在 1 个 `.mp3/.flac/.wav/.ogg`）。`vi-spotify.elf` 启动时若未发现音频文件，自动写入一个 1 KB 静音 WAV 文件 `/data/vi-patch/radio/spotify_placeholder.wav`，确保零手动配置即可出现 Custom 电台。
4. **原生音量与轮盘封面**：
   - `RI_STATE + 0x20` (`float gain = (vol / 100.0f) / 32768.0f`) 由 `vi-spotify.elf` 同步更新。
   - 封面写入 `/data/vi-patch/radio/covers/0.rgba`（供游戏下次启动初始化），同时在游戏运行期若检测到 `IP_CUR` (`g_base + 0xE802D88`) 指向的 `grcTexture` 有效（128×128、refcount ≥ 2、像素基址 `mem` 合法），直接通过 `kernel_proc_copyin` 热更新 65536 字节纹理内存（自动适配 `icon-bgra.txt`）。

---

## 3. LAN 二进制帧协议 (`VSP1`)

- **传输层**：PS5 端监听 `TCP 0.0.0.0:9125`（开启 `SO_REUSEADDR` 和 `TCP_NODELAY`）；伴侣端作为客户端主动连接 `<PS5_IP>:9125`（单连接模型，新连接接管旧连接，断线自动指数退避重连）。
- **字节序**：全部字段为 **Little-Endian**。

### 3.1 通用帧头（12 字节）

| 偏移 | 类型 | 字段 | 说明 |
|---:|---|---|---|
| `0x00` | `uint32` | `magic` | 固定 `0x31505356` (ASCII `"VSP1"`) |
| `0x04` | `uint8` | `type` | 消息类型 |
| `0x05` | `uint8` | `flags` | 标志位（默认 `0`） |
| `0x06` | `uint16` | `seq` | 递增序号 |
| `0x08` | `uint32` | `len` | 载荷字节数（范围 `0 .. 131072`） |

### 3.2 伴侣端 → PS5 消息 (`0x01 .. 0x0F`)

| Type | 名称 | 载荷格式 | 说明 |
|---|---|---|---|
| `0x01` | `VSP_HELLO` | `vsp_hello` (16 B): `u32 proto_ver(1), u32 flags, u8 init_vol(0..100, 0xFF=keep), u8 auto_pause_away(0/1), u8 pad[6]` | 握手配置 |
| `0x02` | `VSP_PCM` | 原始 48000 Hz S16LE Stereo PCM（4 字节整数倍，推荐 2048 B = 512 帧 ≈ 10.67 ms） | 写入 PS5 暂存环并注入 `RI_STATE` |
| `0x03` | `VSP_FLUSH` | 空（0 B） | 清空 PS5 暂存环并递增 `RI_STATE + 0x40`（切歌零残音） |
| `0x04` | `VSP_META` | 3 段以 `\0` 分隔的 UTF-8 字符串：`station\0title\0artist\0`（≤ 512 B） | 格式化为 `station~n~title~n~artist` 写入 `RI_TITLE` (`0xE7C6CC0`) |
| `0x05` | `VSP_COVER` | 固定 `65536` 字节（128×128 RGBA8888，行宽 512 B） | 落盘 `covers/0.rgba` 并实时热更新轮盘纹理 |
| `0x06` | `VSP_PLAYSTATE` | `u8 state` (`0=stopped, 1=playing, 2=paused, 3=buffering`) | 伴侣端播放状态通知 |
| `0x07` | `VSP_SET_VOL` | `u8 vol` (`0..100`) | 从 Spotify App 侧同步音量至 PS5 |
| `0x08` | `VSP_PING` | 任意 0..16 B | 心跳保活，PS5 回复 `VSP_PONG` |
| `0x0F` | `VSP_SHUTDOWN` | 空（0 B） | 优雅关闭 PS5 `vi-spotify.elf` 并释放 9118/9112/9120 端口 |

### 3.3 PS5 → 伴侣端 消息 (`0x81 .. 0x8F`)

| Type | 名称 | 载荷格式 | 说明 |
|---|---|---|---|
| `0x81` | `VSP_WELCOME` | `vsp_welcome` (24 B): `u32 proto_ver(1), u32 app_ver(0x00010000), i32 gta_pid, u32 flags, u8 volume, u8 pad[7]` | 握手确认 |
| `0x82` | `VSP_CMD` | `vsp_cmd` (8 B): `u8 cmd_id, u8 pad[3], i32 arg` | 转发游戏内操作给伴侣端 |
| `0x83` | `VSP_STATUS` | `vsp_status` (32 B) | 每 ~100 ms 上报一次游戏缓冲水位与状态 |
| `0x88` | `VSP_PONG` | 原样回显 `VSP_PING` 载荷 | 心跳响应 |

#### `VSP_CMD.cmd_id` 定义
- `1 = NEXT`（轮盘 `R2` 或 `L3 + 右`）
- `2 = PREV`（轮盘 `L2` 或 `L3 + 左`）
- `3 = PAUSE`（VI-Patch 设置关闭 / 游戏退出）
- `4 = RESUME`（VI-Patch 设置开启 / 进游戏就绪）
- `5 = VOL`（`arg = 0..100`，VI-Patch Radio Volume 调节）
- `6 = FOLDER`（`arg = k`，轮盘 `L3` 切歌单）
- `7 = AWAY_PAUSE`（检测到 `RI_STATE` 连续 >1.5s 未消费音频：下车 / 换台 / 暂停菜单）
- `8 = AWAY_RESUME`（检测到 `RI_STATE` 恢复消费音频：重新收听 Custom 台）

#### `VSP_STATUS`（32 字节）
```c
struct vsp_status {
    uint32_t flags;          // bit0:gta_found, bit1:ri_ready, bit2:icon_ready, bit3:listening, bit4:in_vehicle, bit5:user_paused
    uint32_t queued_frames;  // GTA VI RI_STATE 环内当前排队帧数 (wpos - rpos)
    uint32_t staging_frames; // vi-spotify.elf 内存暂存环帧数
    uint32_t rpos;           // RI_STATE.rpos
    uint32_t wpos;           // RI_STATE.wpos
    uint32_t underruns;      // RI_STATE stats[2]
    uint8_t  volume;         // 当前音量 0..100
    uint8_t  reserved[7];
};
```

---

## 4. 缓冲流控与低延迟策略

- **GTA VI `RI_STATE` 环**：容量 `65536` 帧（1.36 s），目标水位 `RI_HIGH = 14400` 帧（0.30 s）。
- **PS5 暂存环**：容量 `32768` 帧（128 KB ≈ 0.68 s）；当暂存环占用超过 `16384` 帧时，PS5 暂停从 TCP 读取 `VSP_PCM`，利用 TCP 流控自然背压伴侣端，同时保证控制包及时响应。
- **切歌零延迟**：伴侣端切歌或收到 `NEXT/PREV` 时立即发 `VSP_FLUSH`，PS5 同步清空暂存环并递增 `RI_STATE + 0x40`，游戏内立刻静音旧歌无缝切入新歌。
